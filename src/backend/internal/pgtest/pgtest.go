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
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
}

// New tạo database mới trên cụm test, chạy bootstrap rồi xóa database khi test xong.
func New(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	c := getCluster(t)

	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	db := &DB{server: c.server, name: "pgtest_" + hex.EncodeToString(buf), binDir: c.binDir}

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
	defer lock.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(bootstrapLock))

	conn, err := pgx.Connect(ctx, db.AdminURL())
	if err != nil {
		t.Fatalf("pgtest: kết nối database test: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("pgtest: chạy bootstrap.sql: %v", err)
	}
	for _, svc := range Services {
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

type cluster struct {
	server *url.URL
	binDir string
}

var (
	clusterMu  sync.Mutex
	clusterVal *cluster
	clusterErr error
	// keepAlive giữ đầu ghi của ống stdin nối với tiến trình giữ postgres;
	// tiến trình test thoát thì ống đóng và postgres dừng.
	keepAlive *os.File
)

func getCluster(t *testing.T) *cluster {
	t.Helper()
	clusterMu.Lock()
	defer clusterMu.Unlock()
	if clusterVal == nil && clusterErr == nil {
		clusterVal, clusterErr = startCluster()
	}
	if clusterErr != nil {
		t.Fatalf("pgtest: %v", clusterErr)
	}
	return clusterVal
}

func startCluster() (*cluster, error) {
	if raw := os.Getenv("TEST_DATABASE_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("TEST_DATABASE_URL không hợp lệ: %w", err)
		}
		u.Path = "/postgres"
		return &cluster{server: u}, nil
	}

	binDir := findBinDir()
	if binDir == "" {
		return nil, fmt.Errorf("cần TEST_DATABASE_URL, hoặc initdb và postgres trong PATH")
	}
	dir, err := os.MkdirTemp("", "pgtest-")
	if err != nil {
		return nil, err
	}
	data := filepath.Join(dir, "data")
	initdb := exec.Command(filepath.Join(binDir, "initdb"),
		"-D", data, "-U", "postgres", "--auth=trust", "-E", "UTF8", "--locale=C", "--no-sync")
	if out, err := initdb.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("initdb: %v\n%s", err, out)
	}

	logFile, err := os.Create(filepath.Join(dir, "postgres.log"))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	defer logFile.Close()
	// sh giữ postgres tới khi stdin đóng (tiến trình test thoát), rồi dừng
	// postgres và xóa thư mục tạm.
	script := `"$0" "$@" & pid=$!; cat >/dev/null; kill -INT "$pid"; wait "$pid"; rm -rf "$PGTEST_DIR"`
	cmd := exec.Command("sh", "-c", script, filepath.Join(binDir, "postgres"),
		"-D", data, "-k", dir, "-p", "5432",
		"-c", "listen_addresses=", "-c", "fsync=off", "-c", "full_page_writes=off",
		"-c", "synchronous_commit=off", "-c", "max_connections=200")
	cmd.Env = append(os.Environ(), "PGTEST_DIR="+dir)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("chạy postgres: %w", err)
	}
	keepAlive = stdin.(*os.File)

	server := &url.URL{
		Scheme:   "postgres",
		User:     url.User("postgres"),
		Path:     "/postgres",
		RawQuery: url.Values{"host": {dir}, "port": {"5432"}}.Encode(),
	}
	ctx := context.Background()
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := pgx.Connect(ctx, server.String())
		if err == nil {
			conn.Close(ctx)
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(dir, "postgres.log"))
			return nil, fmt.Errorf("postgres không sẵn sàng: %v\n%s", err, log)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return &cluster{server: server, binDir: binDir}, nil
}

// findBinDir tìm thư mục chứa initdb và postgres: PATH trước, rồi pg_config,
// rồi bản mới nhất trong /usr/lib/postgresql.
func findBinDir() string {
	has := func(dir string) bool {
		for _, name := range []string{"initdb", "postgres", "pg_dump"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				return false
			}
		}
		return true
	}
	if p, err := exec.LookPath("initdb"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil && has(filepath.Dir(real)) {
			return filepath.Dir(real)
		}
		if has(filepath.Dir(p)) {
			return filepath.Dir(p)
		}
	}
	if out, err := exec.Command("pg_config", "--bindir").Output(); err == nil {
		if dir := strings.TrimSpace(string(out)); has(dir) {
			return dir
		}
	}
	dirs, _ := filepath.Glob("/usr/lib/postgresql/*/bin")
	slices.SortFunc(dirs, func(a, b string) int {
		return versionOf(b) - versionOf(a)
	})
	for _, dir := range dirs {
		if has(dir) {
			return dir
		}
	}
	return ""
}

func versionOf(binDir string) int {
	var v int
	fmt.Sscanf(filepath.Base(filepath.Dir(binDir)), "%d", &v)
	return v
}
