package pgtest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func connect(t *testing.T, url string) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("kết nối: %v", err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return conn
}

func queryStrings(t *testing.T, conn *pgx.Conn, sql string, args ...any) []string {
	t.Helper()
	rows, err := conn.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantRoles() []string {
	var roles []string
	for _, svc := range Services {
		roles = append(roles, svc+"_app", svc+"_migrator")
	}
	slices.Sort(roles)
	return roles
}

func wantAppRoles() []string {
	var roles []string
	for _, svc := range Services {
		roles = append(roles, svc+"_app")
	}
	return roles
}

func TestBootstrapCreatesSchemasAndRoles(t *testing.T) {
	db := New(t)
	conn := connect(t, db.AdminURL())

	if len(Services) != 12 {
		t.Fatalf("Services có %d phần tử, muốn 12", len(Services))
	}
	for _, svc := range Services {
		owner := queryStrings(t, conn,
			`SELECT pg_get_userbyid(nspowner)::text FROM pg_namespace WHERE nspname = $1`, svc)
		if len(owner) != 1 || owner[0] != svc+"_migrator" {
			t.Errorf("schema %s: chủ %v, muốn %s_migrator", svc, owner, svc)
		}
	}

	roles := queryStrings(t, conn,
		`SELECT rolname::text FROM pg_roles WHERE rolname = ANY($1) ORDER BY rolname`, wantRoles())
	if !slices.Equal(roles, wantRoles()) {
		t.Errorf("role: %v, muốn %v", roles, wantRoles())
	}

	exts := queryStrings(t, conn, `
		SELECT e.extname::text FROM pg_extension e
		JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE n.nspname = 'extensions' ORDER BY e.extname`)
	if !slices.Equal(exts, []string{"pg_trgm", "unaccent"}) {
		t.Errorf("extension trong schema extensions: %v", exts)
	}
}

func TestBootstrapIsIdempotent(t *testing.T) {
	db := New(t)
	before := db.dumpSchema(t)
	db.bootstrap(t)
	after := db.dumpSchema(t)
	if before != after {
		t.Errorf("chạy bootstrap lần hai làm đổi schema\n--- trước\n%s\n--- sau\n%s", before, after)
	}
}

func requireSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("lỗi %v, muốn SQLSTATE %s", err, code)
	}
}

func TestAppRoleIsConfined(t *testing.T) {
	ctx := context.Background()
	db := New(t)

	mig := connect(t, db.MigratorURL("localization"))
	if _, err := mig.Exec(ctx, `CREATE TABLE localization.probe (id int)`); err != nil {
		t.Fatalf("localization_migrator tạo bảng: %v", err)
	}

	app := connect(t, db.AppURL("identity"))
	_, err := app.Exec(ctx, `CREATE TABLE identity.probe (id int)`)
	requireSQLState(t, err, "42501")
	_, err = app.Exec(ctx, `SELECT * FROM localization.probe`)
	requireSQLState(t, err, "42501")

	admin := connect(t, db.AdminURL())
	bad := queryStrings(t, admin, `
		SELECT rolname::text FROM pg_roles
		WHERE rolname = ANY($1)
		  AND (rolsuper OR has_database_privilege(oid, current_database(), 'CREATE'))`, wantRoles())
	if len(bad) > 0 {
		t.Errorf("role là superuser hoặc có CREATE trên database: %v", bad)
	}
}

func TestAppRoleUsesOwnSchema(t *testing.T) {
	ctx := context.Background()
	db := New(t)

	mig := connect(t, db.MigratorURL("catalog"))
	if _, err := mig.Exec(ctx, `
		CREATE TABLE catalog.probe (id bigint GENERATED ALWAYS AS IDENTITY, name text);
		SELECT extensions.unaccent('Cà phê')`); err != nil {
		t.Fatalf("catalog_migrator: %v", err)
	}

	app := connect(t, db.AppURL("catalog"))
	if _, err := app.Exec(ctx, `
		INSERT INTO catalog.probe (name) VALUES (extensions.unaccent('Cà phê'));
		UPDATE catalog.probe SET name = name;
		DELETE FROM catalog.probe`); err != nil {
		t.Errorf("catalog_app làm DML trên bảng của mình: %v", err)
	}

	other := connect(t, db.AppURL("identity"))
	_, err := other.Exec(ctx, `SELECT extensions.unaccent('a')`)
	requireSQLState(t, err, "42501")
}

func TestAppRoleSearchPath(t *testing.T) {
	db := New(t)
	for _, svc := range Services {
		conn := connect(t, db.AppURL(svc))
		got := queryStrings(t, conn, `SELECT current_setting('search_path')`)
		// PostgreSQL trích dẫn tên trùng từ khóa, ví dụ "order".
		want := pgx.Identifier{svc}.Sanitize()
		if len(got) != 1 || (got[0] != svc && got[0] != want) {
			t.Errorf("%s_app: search_path = %v, muốn %s", svc, got, svc)
		}
	}
}

func TestBootstrapTwiceKeepsRoleSettings(t *testing.T) {
	db := New(t, "sample")
	conn := connect(t, db.AdminURL())
	const q = `SELECT r.rolname::text || '=' || array_to_string(s.setconfig, ',')
		FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole
		WHERE r.rolname = ANY($1) ORDER BY 1`
	before := queryStrings(t, conn, q, wantAppRoles())
	if len(before) != len(Services) {
		t.Fatalf("role có search_path: %d, muốn %d", len(before), len(Services))
	}
	db.bootstrap(t)
	after := queryStrings(t, conn, q, wantAppRoles())
	if !slices.Equal(before, after) {
		t.Errorf("chạy bootstrap lần hai làm đổi cài đặt role\n%v\n%v", before, after)
	}
}

func TestExtraServicesSchemaRolesPermissions(t *testing.T) {
	ctx := context.Background()
	db := New(t, "sample", "stock_item")
	admin := connect(t, db.AdminURL())

	for _, svc := range []string{"sample", "stock_item"} {
		owner := queryStrings(t, admin,
			`SELECT pg_get_userbyid(nspowner)::text FROM pg_namespace WHERE nspname = $1`, svc)
		if len(owner) != 1 || owner[0] != svc+"_migrator" {
			t.Errorf("schema %s: chủ %v, muốn %s_migrator", svc, owner, svc)
		}
		sp := queryStrings(t, connect(t, db.AppURL(svc)), `SELECT current_setting('search_path')`)
		wantPath := pgx.Identifier{svc}.Sanitize()
		if len(sp) != 1 || (sp[0] != svc && sp[0] != wantPath) {
			t.Errorf("%s_app: search_path = %v, muốn %s", svc, sp, svc)
		}
	}

	roles := queryStrings(t, admin,
		`SELECT rolname::text FROM pg_roles WHERE rolname = ANY($1) ORDER BY rolname`, wantRoles())
	if !slices.Equal(roles, wantRoles()) {
		t.Errorf("24 role của Services đổi khi có extra: %v, muốn %v", roles, wantRoles())
	}

	sampleMig := connect(t, db.MigratorURL("sample"))
	if _, err := sampleMig.Exec(ctx, `CREATE TABLE sample.probe (id int)`); err != nil {
		t.Fatalf("sample_migrator tạo bảng: %v", err)
	}
	identityMig := connect(t, db.MigratorURL("identity"))
	if _, err := identityMig.Exec(ctx, `CREATE TABLE identity.probe (id int)`); err != nil {
		t.Fatalf("identity_migrator tạo bảng: %v", err)
	}

	sampleApp := connect(t, db.AppURL("sample"))
	_, err := sampleApp.Exec(ctx, `CREATE TABLE sample.probe2 (id int)`)
	requireSQLState(t, err, "42501")
	_, err = sampleApp.Exec(ctx, `SELECT * FROM identity.probe`)
	requireSQLState(t, err, "42501")
	if _, err := sampleApp.Exec(ctx, `INSERT INTO sample.probe VALUES (1)`); err != nil {
		t.Errorf("sample_app ghi bảng của mình: %v", err)
	}

	for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		got := queryStrings(t, admin,
			`SELECT has_table_privilege('sample_app', 'sample.probe', $1)::text`, priv)
		want := queryStrings(t, admin,
			`SELECT has_table_privilege('identity_app', 'identity.probe', $1)::text`, priv)
		if len(got) != 1 || got[0] != "true" || !slices.Equal(got, want) {
			t.Errorf("quyền %s: sample_app %v, identity_app %v", priv, got, want)
		}
	}
}

func TestNewWithoutExtraHasNoSampleSchema(t *testing.T) {
	db := New(t)
	admin := connect(t, db.AdminURL())
	got := queryStrings(t, admin,
		`SELECT nspname::text FROM pg_namespace WHERE nspname = 'sample'`)
	if len(got) != 0 {
		t.Errorf("schema sample tồn tại khi không xin extra: %v", got)
	}
	// Role thuộc cả cụm nên có thể còn từ test khác đã chạy trước; chỉ schema
	// của database mới này phải vắng.
}

// const pgtestChildEnv canh tiến trình con trong TestNewRejectsBadServiceName.
const pgtestChildEnv = "PGTEST_CHILD_BAD_NAME"

func TestNewRejectsBadServiceName(t *testing.T) {
	if os.Getenv(pgtestChildEnv) == "1" {
		db := New(t, "Sample")
		t.Fatalf("New chấp nhận tên sai mẫu, đã tạo database %s", db.name)
	}
	clusterURL := getCluster(t).server.String()
	var out bytes.Buffer
	cmd := exec.Command(os.Args[0], "-test.run=^TestNewRejectsBadServiceName$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), pgtestChildEnv+"=1", "TEST_DATABASE_URL="+clusterURL)
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err == nil {
		t.Fatalf("tiến trình con phải thoát khác 0 khi gọi New với tên sai:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "không khớp") {
		t.Fatalf("tiến trình con phải in lỗi không khớp:\n%s", out.String())
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, clusterURL)
	if err != nil {
		t.Fatalf("kết nối cụm: %v", err)
	}
	defer admin.Close(ctx)
	roles := queryStrings(t, admin,
		`SELECT rolname::text FROM pg_roles WHERE rolname IN ('Sample_app', 'Sample_migrator')`)
	if len(roles) != 0 {
		t.Errorf("role Sample tồn tại sau khi New bị từ chối: %v", roles)
	}
}

func TestCheckServiceNames(t *testing.T) {
	for _, bad := range []string{"", "Sample", "1sample", "sam-ple", "sam ple", "sample!", "sämple"} {
		if err := checkServiceNames(bad); err == nil {
			t.Errorf("tên %q phải bị từ chối", bad)
		}
	}
	for _, good := range []string{"sample", "stock_item", "order", "a", "a1"} {
		if err := checkServiceNames(good); err != nil {
			t.Errorf("tên %q phải được chấp nhận: %v", good, err)
		}
	}
}
