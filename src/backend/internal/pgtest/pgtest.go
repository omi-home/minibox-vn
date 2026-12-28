// Package pgtest dựng database PostgreSQL đã bootstrap cho test.
//
// Cụm lấy từ TEST_DATABASE_URL (kết nối superuser). TEST_DATABASE_URL phải trỏ
// tới một cụm dùng xong bỏ, vì pgtest ghi đè mật khẩu của mọi role service;
// không bao giờ trỏ tới PostgreSQL của stack dev. Không có biến này thì
// pgtest chạy initdb và postgres trong thư mục tạm, một cụm cho mỗi gói test;
// cụm tự dừng khi tiến trình test kết thúc.
package pgtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Services là 12 service có schema và cặp role riêng, đúng thứ tự trong bootstrap.sql.
var Services = []string{
	"identity", "catalog", "content", "order", "payment", "minixu",
	"inventory", "farm", "purchasing", "finance", "support", "localization",
}

// rolePassword là mật khẩu pgtest đặt cho mọi role service; chỉ dùng trong cụm test.
const rolePassword = "pgtest"

// bootstrapLock là khóa advisory trên database postgres, giữ trong lúc bootstrap
// vì role là của cả cụm.
const bootstrapLock = 0x6d696e69626f78

// DB là một database riêng của một test, đã chạy bootstrap.sql.
type DB struct {
	server *url.URL // superuser, database postgres
	name   string
	binDir string
	extra  []string // service ngoài Services được xin thêm ở phiên bootstrap
}

// serviceNamePattern là mẫu tên service hợp lệ: chữ thường, số, gạch dưới.
var serviceNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// checkServiceNames kiểm tra một tên service khớp serviceNamePattern.
func checkServiceNames(names ...string) error {
	for _, name := range names {
		if !serviceNamePattern.MatchString(name) {
			return fmt.Errorf("pgtest: tên service %q không khớp %s", name, serviceNamePattern.String())
		}
	}
	return nil
}

// New tạo database mới trên cụm test, chạy bootstrap rồi xóa database khi test xong.
// Mỗi tên trong extra là một service ngoài Services: schema và cặp role của nó
// được dựng thêm với quyền như một service thật. Tên sai mẫu thì test hỏng.
func New(t *testing.T, extra ...string) *DB {
	t.Helper()
	for _, name := range extra {
		if err := checkServiceNames(name); err != nil {
			t.Fatalf("%v", err)
		}
	}
	ctx := context.Background()
	c := getCluster(t)

	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	db := &DB{server: c.server, name: "pgtest_" + hex.EncodeToString(buf), binDir: c.binDir, extra: extra}

	conn, err := pgx.Connect(ctx, c.server.String())
	if err != nil {
		t.Fatalf("pgtest: kết nối cụm: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
		t.Fatalf("pgtest: tạo database: %v", err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, c.server.String())
		if err != nil {
			t.Errorf("pgtest: kết nối cụm để xóa database: %v", err)
			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("pgtest: xóa database: %v", err)
		}
	})
	db.bootstrap(t)
	return db
}

// AdminURL trả chuỗi kết nối superuser tới database của test.
func (db *DB) AdminURL() string {
	u := *db.server
	u.Path = "/" + db.name
	return u.String()
}

// AppURL trả chuỗi kết nối role <svc>_app tới database của test.
func (db *DB) AppURL(svc string) string { return db.roleURL(svc + "_app") }

// MigratorURL trả chuỗi kết nối role <svc>_migrator tới database của test.
func (db *DB) MigratorURL(svc string) string { return db.roleURL(svc + "_migrator") }

func (db *DB) roleURL(role string) string {
	u := *db.server
	u.User = url.UserPassword(role, rolePassword)
	u.Path = "/" + db.name
	return u.String()
}

// bootstrap chạy bootstrap.sql trên database của test và đặt mật khẩu test cho
// các role, trong lúc giữ khóa advisory trên database postgres.
func (db *DB) bootstrap(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	sql, err := os.ReadFile(bootstrapPath())
	if err != nil {
		t.Fatalf("pgtest: đọc bootstrap.sql: %v", err)
	}

	lock, err := pgx.Connect(ctx, db.server.String())
	if err != nil {
		t.Fatalf("pgtest: kết nối cụm: %v", err)
	}
	defer lock.Close(ctx)
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(bootstrapLock)); err != nil {
		t.Fatalf("pgtest: lấy khóa bootstrap: %v", err)
	}
	defer func() {
		if _, err := lock.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(bootstrapLock)); err != nil {
			t.Errorf("pgtest: nhả khóa bootstrap: %v", err)
		}
	}()

	conn, err := pgx.Connect(ctx, db.AdminURL())
	if err != nil {
		t.Fatalf("pgtest: kết nối database test: %v", err)
	}
	defer conn.Close(ctx)
	if len(db.extra) > 0 {
		// SET không nhận tham số nên ghép chuỗi; tên đã qua checkServiceNames.
		stmt := fmt.Sprintf("SET minibox.extra_services = '%s'", strings.Join(db.extra, ","))
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("pgtest: đặt minibox.extra_services: %v", err)
		}
	}
	if _, err := conn.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("pgtest: chạy bootstrap.sql: %v", err)
	}
	allServices := append(slices.Clone(Services), db.extra...)
	for _, svc := range allServices {
		for _, role := range []string{svc + "_migrator", svc + "_app"} {
			// ALTER ROLE không nhận tham số nên ghép chuỗi; mật khẩu là hằng của test.
			stmt := fmt.Sprintf("ALTER ROLE %s PASSWORD '%s'", pgx.Identifier{role}.Sanitize(), rolePassword)
			if _, err := conn.Exec(ctx, stmt); err != nil {
				t.Fatalf("pgtest: đặt mật khẩu %s: %v", role, err)
			}
		}
	}
}

// dumpSchema trả pg_dump --schema-only của database test, bỏ các dòng
// \restrict/\unrestrict có khóa ngẫu nhiên mỗi lần chạy.
func (db *DB) dumpSchema(t *testing.T) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command(db.tool("pg_dump"), "--schema-only", "--dbname="+db.AdminURL())
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pgtest: pg_dump: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(string(out), "\n")
	lines = slices.DeleteFunc(lines, func(l string) bool {
		return strings.HasPrefix(l, `\restrict `) || strings.HasPrefix(l, `\unrestrict `)
	})
	return strings.Join(lines, "\n")
}

func (db *DB) tool(name string) string {
	if db.binDir != "" {
		return filepath.Join(db.binDir, name)
	}
	return name
}

// bootstrapPath trả đường dẫn database/bootstrap/bootstrap.sql ở gốc repo.
func bootstrapPath() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "database", "bootstrap", "bootstrap.sql")
}
