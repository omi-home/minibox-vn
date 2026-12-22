package pgtest

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// AssertState dựng schema svc hai lần trên hai database mới, một lần từ
// scripts/ và một lần từ tables/ trong databaseDir, rồi so pg_dump --schema-only
// của hai bên (bỏ qua schema_version). Lệch thì test hỏng và in từng dòng lệch.
func AssertState(t *testing.T, svc string, databaseDir fs.FS) {
	t.Helper()
	if diff := stateDiff(t, svc, databaseDir); diff != "" {
		t.Fatalf("pgtest: schema %s dựng từ scripts/ lệch với tables/ "+
			"(- chỉ có ở scripts/, + chỉ có ở tables/):\n%s", svc, diff)
	}
}

// stateDiff trả các dòng lệch giữa schema dựng từ scripts/ và từ tables/,
// rỗng khi giống nhau.
func stateDiff(t *testing.T, svc string, databaseDir fs.FS) string {
	t.Helper()
	fromScripts := buildSchema(t, svc, databaseDir, "pre-deployment", "migrations", "post-deployment")
	fromTables := buildSchema(t, svc, databaseDir, "")
	return lineDiff(fromScripts, fromTables)
}

// buildSchema áp file .sql trong các thư mục con của databaseDir (tables/ nếu
// subdirs là ""; ngược lại scripts/<subdir>) bằng role migrator vào một database
// mới rồi trả bản dump của database. Không dùng migrate.Run vì gói migrate
// import pgtest trong test của nó.
func buildSchema(t *testing.T, svc string, databaseDir fs.FS, subdirs ...string) string {
	t.Helper()
	ctx := context.Background()
	db := New(t)

	dirs := []string{"tables"}
	if subdirs[0] != "" {
		dirs = nil
		for _, s := range subdirs {
			dirs = append(dirs, path.Join("scripts", s))
		}
	}
	cfg, err := pgx.ParseConfig(db.MigratorURL(svc))
	if err != nil {
		t.Fatalf("pgtest: chuỗi kết nối: %v", err)
	}
	cfg.RuntimeParams["search_path"] = pgx.Identifier{svc}.Sanitize()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pgtest: kết nối %s_migrator: %v", svc, err)
	}
	defer conn.Close(ctx)

	for _, dir := range dirs {
		entries, err := fs.ReadDir(databaseDir, dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("pgtest: đọc %s: %v", dir, err)
		}
		for _, e := range entries { // ReadDir đã sắp theo tên
			if e.IsDir() || path.Ext(e.Name()) != ".sql" {
				continue
			}
			sql, err := fs.ReadFile(databaseDir, path.Join(dir, e.Name()))
			if err != nil {
				t.Fatalf("pgtest: đọc %s: %v", e.Name(), err)
			}
			if _, err := conn.Exec(ctx, string(sql)); err != nil {
				t.Fatalf("pgtest: áp %s/%s: %v", dir, e.Name(), err)
			}
		}
	}
	return db.dumpSchema(t)
}

// lineDiff trả các dòng chỉ có ở một bên: "- " cho a, "+ " cho b.
func lineDiff(a, b string) string {
	as, bs := strings.Split(a, "\n"), strings.Split(b, "\n")
	count := map[string]int{}
	for _, l := range bs {
		count[l]++
	}
	var out []string
	for _, l := range as {
		if count[l] > 0 {
			count[l]--
		} else {
			out = append(out, "- "+l)
		}
	}
	count = map[string]int{}
	for _, l := range as {
		count[l]++
	}
	for _, l := range bs {
		if count[l] > 0 {
			count[l]--
		} else {
			out = append(out, "+ "+l)
		}
	}
	return strings.Join(out, "\n")
}
