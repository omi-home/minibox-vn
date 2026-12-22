package migrate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/internal/pgtest"
)

func file(sql string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(sql)} }

func queryStrings(t *testing.T, url, sql string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("kết nối: %v", err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func journal(t *testing.T, db *pgtest.DB) []string {
	t.Helper()
	return queryStrings(t, db.AdminURL(), `SELECT script FROM identity.schema_version ORDER BY script`)
}

func tables(t *testing.T, db *pgtest.DB) []string {
	t.Helper()
	return queryStrings(t, db.AdminURL(),
		`SELECT tablename::text FROM pg_tables WHERE schemaname = 'identity' ORDER BY tablename`)
}

func TestRunAppliesOnce(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts := fstest.MapFS{
		"migrations/0002_b.sql": file(`CREATE TABLE b (id int);`),
		"migrations/0001_a.sql": file(`CREATE TABLE a (id int);`),
	}

	applied, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts)
	if err != nil {
		t.Fatalf("lần đầu: %v", err)
	}
	if want := []string{"0001_a.sql", "0002_b.sql"}; !slices.Equal(applied, want) {
		t.Errorf("lần đầu áp %v, muốn %v", applied, want)
	}

	applied, err = Run(ctx, db.MigratorURL("identity"), "identity", scripts)
	if err != nil {
		t.Fatalf("lần hai: %v", err)
	}
	if len(applied) != 0 {
		t.Errorf("lần hai áp %v, muốn rỗng", applied)
	}
	if got := tables(t, db); !slices.Equal(got, []string{"a", "b", "schema_version"}) {
		t.Errorf("bảng: %v", got)
	}
}

func TestRunRejectsEditedScript(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts := fstest.MapFS{"migrations/0001_a.sql": file("CREATE TABLE a (id int);\r\nCOMMENT ON TABLE a IS 'a';\r\n")}
	if _, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("lần đầu: %v", err)
	}

	lf := fstest.MapFS{
		"migrations/0001_a.sql": file("CREATE TABLE a (id int);\nCOMMENT ON TABLE a IS 'a';\n"),
	}
	if _, err := Run(ctx, db.MigratorURL("identity"), "identity", lf); err != nil {
		t.Fatalf("đổi CRLF thành LF bị coi là sửa: %v", err)
	}

	edited := fstest.MapFS{
		"migrations/0001_a.sql":         file("CREATE TABLE a (id bigint);\n"),
		"migrations/0002_b.sql":         file("CREATE TABLE b (id int);\n"),
		"pre-deployment/0001_pre.sql":   file("CREATE TABLE pre (id int);\n"),
		"post-deployment/0001_post.sql": file("CREATE TABLE post (id int);\n"),
	}
	applied, err := Run(ctx, db.MigratorURL("identity"), "identity", edited)
	if err == nil || !strings.Contains(err.Error(), "0001_a.sql") {
		t.Fatalf("lỗi %v, muốn nêu 0001_a.sql", err)
	}
	if len(applied) != 0 {
		t.Errorf("áp %v khi có script bị sửa", applied)
	}
	if got := tables(t, db); !slices.Equal(got, []string{"a", "schema_version"}) {
		t.Errorf("bảng sau khi từ chối: %v", got)
	}
}

func TestRunRollsBackFailedScript(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts := fstest.MapFS{
		"migrations/0001_bad.sql": file(`CREATE TABLE half (id int); SELECT * FROM missing;`),
	}

	_, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts)
	if err == nil || !strings.Contains(err.Error(), "0001_bad.sql") {
		t.Fatalf("lỗi %v, muốn nêu 0001_bad.sql", err)
	}
	if got := tables(t, db); !slices.Equal(got, []string{"schema_version"}) {
		t.Errorf("bảng còn lại: %v", got)
	}
	if got := journal(t, db); len(got) != 0 {
		t.Errorf("journal còn dòng: %v", got)
	}
}

func TestRunIsSafeConcurrently(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	// CREATE TABLE không có IF NOT EXISTS: áp hai lần thì lỗi.
	scripts := fstest.MapFS{
		"migrations/0001_a.sql": file(`CREATE TABLE a (id int);`),
		"migrations/0002_b.sql": file(`CREATE TABLE b (id int);`),
	}

	var wg sync.WaitGroup
	results := make([][]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			results[i], errs[i] = Run(ctx, db.MigratorURL("identity"), "identity", scripts)
		})
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
	}
	all := append(slices.Clone(results[0]), results[1]...)
	slices.Sort(all)
	if want := []string{"0001_a.sql", "0002_b.sql"}; !slices.Equal(all, want) {
		t.Errorf("hai Run áp %v và %v, muốn mỗi script đúng một lần", results[0], results[1])
	}
	if got := journal(t, db); !slices.Equal(got, []string{"0001_a.sql", "0002_b.sql"}) {
		t.Errorf("journal: %v", got)
	}
}

func TestRunRepeatsDeploymentScripts(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts := fstest.MapFS{
		"migrations/0001_runs.sql":      file(`CREATE TABLE runs (id int GENERATED ALWAYS AS IDENTITY, phase text);`),
		"pre-deployment/0001_pre.sql":   file(`DO $$ BEGIN IF to_regclass('runs') IS NOT NULL THEN INSERT INTO runs (phase) VALUES ('pre'); END IF; END $$;`),
		"post-deployment/0001_post.sql": file(`INSERT INTO runs (phase) VALUES ('post');`),
	}

	for range 2 {
		if _, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
			t.Fatal(err)
		}
	}
	got := queryStrings(t, db.AdminURL(), `SELECT phase FROM identity.runs ORDER BY id`)
	if want := []string{"post", "pre", "post"}; !slices.Equal(got, want) {
		t.Errorf("runs: %v, muốn %v", got, want)
	}
	if got := journal(t, db); !slices.Equal(got, []string{"0001_runs.sql"}) {
		t.Errorf("journal: %v, muốn chỉ có migration", got)
	}
}

func TestRunIfRequested(t *testing.T) {
	ctx := context.Background()
	scripts := fstest.MapFS{"migrations/0001_a.sql": file(`CREATE TABLE a (id int);`)}

	t.Setenv(ConnectionEnv, "")
	handled, err := RunIfRequested(ctx, []string{"identity"}, "identity", scripts)
	if handled || err != nil {
		t.Errorf("không có --migrate: handled=%v err=%v", handled, err)
	}
	handled, err = RunIfRequested(ctx, []string{"identity", "--migrate"}, "identity", scripts)
	if !handled || err == nil || !strings.Contains(err.Error(), ConnectionEnv) {
		t.Errorf("thiếu biến: handled=%v err=%v, muốn lỗi nêu %s", handled, err, ConnectionEnv)
	}

	db := pgtest.New(t)
	t.Setenv(ConnectionEnv, db.MigratorURL("identity"))
	handled, err = RunIfRequested(ctx, []string{"identity", "--migrate"}, "identity", scripts)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if got := journal(t, db); !slices.Equal(got, []string{"0001_a.sql"}) {
		t.Errorf("journal: %v", got)
	}
}

func TestRunHidesJournalFromAppRole(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts := fstest.MapFS{"migrations/0001_a.sql": file(`CREATE TABLE a (id int);`)}
	if _, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatal(err)
	}

	// Journal cũ đã cấp quyền cho app: lần Run sau phải thu hồi lại.
	mig, err := pgx.Connect(ctx, db.MigratorURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close(ctx)
	if _, err := mig.Exec(ctx, `GRANT ALL ON identity.schema_version TO identity_app`); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatal(err)
	}

	app, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(ctx)
	for _, stmt := range []string{
		`INSERT INTO identity.schema_version (script, checksum) VALUES ('x.sql', 'x')`,
		`UPDATE identity.schema_version SET checksum = 'x'`,
		`DELETE FROM identity.schema_version`,
	} {
		_, err := app.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: lỗi %v, muốn SQLSTATE 42501", stmt, err)
		}
	}
	if _, err := app.Exec(ctx, `INSERT INTO identity.a VALUES (1); UPDATE identity.a SET id = 2; DELETE FROM identity.a`); err != nil {
		t.Errorf("app dùng bảng do migration tạo: %v", err)
	}
}
