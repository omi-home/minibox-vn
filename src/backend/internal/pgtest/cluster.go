package pgtest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"minibox/internal/testwait"
)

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
	//nolint:unused // giữ ống stdin mở để postgres không dừng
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
	return startLocalCluster()
}

// startLocalCluster dựng cụm postgres cục bộ trong thư mục tạm.
func startLocalCluster() (*cluster, error) {
	binDir := findBinDir()
	if binDir == "" {
		return nil, fmt.Errorf("cần TEST_DATABASE_URL, hoặc initdb và postgres trong PATH")
	}
	dir, err := os.MkdirTemp("", "pgtest-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	if err = initClusterDir(binDir, dir); err != nil {
		return nil, err
	}
	server, err := runPostgres(binDir, dir)
	if err != nil {
		return nil, err
	}
	// Hết giờ chờ kết nối thì không xóa dir ở đây: script sh xóa sau khi dừng
	// postgres, nên lỗi chờ giữ lại ở waitErr riêng để defer không xét tới.
	waitErr := waitPostgresReady(server, dir)
	if waitErr != nil {
		return nil, waitErr
	}
	return &cluster{server: server, binDir: binDir}, nil
}

// initClusterDir chạy initdb vào thư mục data trong dir.
func initClusterDir(binDir, dir string) error {
	data := filepath.Join(dir, "data")
	initdb := exec.Command(filepath.Join(binDir, "initdb"),
		"-D", data, "-U", "postgres", "--auth=trust", "-E", "UTF8", "--locale=C", "--no-sync")
	if out, err := initdb.CombinedOutput(); err != nil {
		return fmt.Errorf("initdb: %w\n%s", err, out)
	}
	return nil
}

// runPostgres khởi chạy postgres trong dir.
func runPostgres(binDir, dir string) (*url.URL, error) {
	logFile, err := os.Create(filepath.Join(dir, "postgres.log"))
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	data := filepath.Join(dir, "data")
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
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("chạy postgres: %w", err)
	}
	keepAlive = stdin.(*os.File)

	server := &url.URL{
		Scheme:   "postgres",
		User:     url.User("postgres"),
		Path:     "/postgres",
		RawQuery: url.Values{"host": {dir}, "port": {"5432"}}.Encode(),
	}
	return server, nil
}

// waitPostgresReady chờ pgx kết nối được tới server; hết 30 giây thì trả lỗi
// cuối cùng kèm log của postgres.
func waitPostgresReady(server *url.URL, dir string) error {
	ctx := context.Background()
	var lastErr error
	ok := testwait.Poll(30*time.Second, 50*time.Millisecond, func() bool {
		conn, err := pgx.Connect(ctx, server.String())
		if err != nil {
			lastErr = err
			return false
		}
		conn.Close(ctx)
		return true
	})
	if ok {
		return nil
	}
	log, _ := os.ReadFile(filepath.Join(dir, "postgres.log"))
	return fmt.Errorf("postgres không sẵn sàng: %w\n%s", lastErr, log)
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
	if _, err := fmt.Sscanf(filepath.Base(filepath.Dir(binDir)), "%d", &v); err != nil {
		return 0
	}
	return v
}
