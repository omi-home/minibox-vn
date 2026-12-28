package pgtest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// AssertState dựng schema svc hai lần trên hai database mới, một lần từ
// scripts/ và một lần từ tables/ trong databaseDir, rồi so pg_dump --schema-only
// của hai bên (bỏ qua schema_version). Hai bên khác nhau, kể cả chỉ khác thứ tự
// cột, thì test hỏng và in các dòng lệch. scripts/migrations và tables/ phải có
// ít nhất một file .sql; pre-deployment và post-deployment có thể vắng.
//
// Các file trong tables/ áp theo thứ tự tên, nên file của một bảng phải đứng
// sau file của các bảng nó tham chiếu. Cột thêm bằng migration nằm cuối bảng
// trong file của bảng đó, vì ALTER TABLE ADD COLUMN luôn thêm vào cuối.
func AssertState(t *testing.T, svc string, databaseDir fs.FS) {
	t.Helper()
	diff, err := stateDiff(t, svc, databaseDir)
	if err != nil {
		t.Fatalf("pgtest: %v", err)
	}
	if diff != "" {
		t.Fatalf("pgtest: schema %s dựng từ scripts/ lệch với tables/ "+
			"(- chỉ có ở scripts/, + chỉ có ở tables/):\n%s", svc, diff)
	}
}

// sqlDir là một thư mục script; optional cho phép thư mục vắng.
type sqlDir struct {
	path     string
	optional bool
}

// stateDiff trả mô tả chỗ lệch giữa schema dựng từ scripts/ và từ tables/,
// rỗng khi hai dump giống hệt nhau. Lỗi trả về là lỗi cấu trúc thư mục.
func stateDiff(t *testing.T, svc string, databaseDir fs.FS) (string, error) {
	t.Helper()
	fromScripts, err := buildSchema(t, svc, databaseDir, []sqlDir{
		{"scripts/pre-deployment", true},
		{"scripts/migrations", false},
		{"scripts/post-deployment", true},
	})
	if err != nil {
		return "", err
	}
	fromTables, err := buildSchema(t, svc, databaseDir, []sqlDir{{"tables", false}})
	if err != nil {
		return "", err
	}
	if fromScripts == fromTables {
		return "", nil
	}
	if diff := lineDiff(fromScripts, fromTables); diff != "" {
		return diff, nil
	}
	return "cùng các dòng, khác thứ tự (thường là thứ tự cột)", nil
}

// buildSchema áp file .sql trong dirs (theo thứ tự tên) bằng role migrator vào
// một database mới rồi trả bản dump của database. Thư mục không optional mà
// vắng hoặc không có file .sql thì trả lỗi. Không dùng migrate.Run vì gói
// migrate import pgtest trong test của nó. svc ngoài Services tự xin thêm
// schema qua New(t, svc), nên AssertState(t, "sample", ...) vẫn chạy.
func buildSchema(t *testing.T, svc string, databaseDir fs.FS, dirs []sqlDir) (string, error) {
	t.Helper()
	ctx := context.Background()

	type file struct{ name, sql string }
	var files []file
	for _, dir := range dirs {
		entries, err := fs.ReadDir(databaseDir, dir.path)
		if errors.Is(err, fs.ErrNotExist) && dir.optional {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("đọc %s: %w", dir.path, err)
		}
		n := 0
		for _, e := range entries { // ReadDir đã sắp theo tên
			if e.IsDir() || path.Ext(e.Name()) != ".sql" {
				continue
			}
			sql, err := fs.ReadFile(databaseDir, path.Join(dir.path, e.Name()))
			if err != nil {
				return "", fmt.Errorf("đọc %s/%s: %w", dir.path, e.Name(), err)
			}
			files = append(files, file{path.Join(dir.path, e.Name()), string(sql)})
			n++
		}
		if n == 0 && !dir.optional {
			return "", fmt.Errorf("%s không có file .sql nào", dir.path)
		}
	}

	db := New(t, extraFor(svc)...)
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
	for _, f := range files {
		if _, err := conn.Exec(ctx, f.sql); err != nil {
			t.Fatalf("pgtest: áp %s: %v", f.name, err)
		}
	}
	return db.dumpSchema(t), nil
}

// extraFor trả [svc] khi svc ngoài Services, rỗng khi svc đã có trong
// Services; AssertState tự xin thêm schema cho service lạ.
func extraFor(svc string) []string {
	for _, known := range Services {
		if known == svc {
			return nil
		}
	}
	return []string{svc}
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
