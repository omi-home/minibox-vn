// Khi chép mẫu: thay tên biến môi trường và bảng kỳ vọng bằng của service mới; giữ cấu trúc test đen hộp qua run.

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/authn"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/pkg/inbox"
	"minibox/pkg/migrate"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/consumer"
)

const (
	testAudience = "minibox"
	testWait     = 30 * time.Second
)

var requiredEnv = []string{"DATABASE_URL", "JWT_ISSUER", "RABBITMQ_URL"}

// newDB dựng DB thật đã migrate schema sample và đặt DATABASE_URL.
func newDB(t *testing.T) {
	t.Helper()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(context.Background(), db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", db.AppURL("sample"))
}

func exec(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var o, e bytes.Buffer
	code = run(context.Background(), args, &o, &e)
	stderr = e.String()
	assertJSONLines(t, stderr)
	return code, o.String(), stderr
}

// assertJSONLines đảm bảo mỗi dòng không rỗng trong s là một đối tượng JSON.
func assertJSONLines(t *testing.T, s string) {
	t.Helper()
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Errorf("dòng stderr không phải JSON: %q: %v", line, err)
		}
	}
}

func setRequired(t *testing.T, missing string) {
	t.Helper()
	for _, k := range requiredEnv {
		v := "x"
		if k == missing {
			v = ""
		}
		t.Setenv(k, v)
	}
}

// TestServerMissingConfig kiểm thiếu từng biến bắt buộc thì thoát 1 và nêu đúng tên biến đó.
func TestServerMissingConfig(t *testing.T) {
	for _, missing := range requiredEnv {
		t.Run(missing, func(t *testing.T) {
			setRequired(t, missing)
			code, _, errOut := exec(t)
			if code != 1 {
				t.Fatalf("thiếu %s: code = %d, muốn 1 (stderr %q)", missing, code, errOut)
			}
			for _, k := range requiredEnv {
				if k == missing && !strings.Contains(errOut, k) {
					t.Errorf("stderr thiếu %s: %q", k, errOut)
				}
			}
		})
	}
	t.Run("thiếu tất cả", func(t *testing.T) {
		setRequired(t, "DATABASE_URL")
		for _, k := range requiredEnv {
			t.Setenv(k, "")
		}
		code, _, errOut := exec(t)
		if code != 1 {
			t.Fatalf("code = %d, muốn 1 (stderr %q)", code, errOut)
		}
		for _, k := range requiredEnv {
			if !strings.Contains(errOut, k) {
				t.Errorf("stderr thiếu %s: %q", k, errOut)
			}
		}
	})
}

func TestBadFlagExitsTwo(t *testing.T) {
	if code, _, _ := exec(t, "--khong-co-co-nay"); code != 2 {
		t.Fatalf("code = %d, muốn 2", code)
	}
}

// TestBadDatabaseURLExitsOne kiểm DATABASE_URL không đọc được thì server thoát 1 và không lắng nghe.
func TestBadDatabaseURLExitsOne(t *testing.T) {
	newDB(t)
	t.Setenv("DATABASE_URL", "postgres://không-hợp-lệ/%zz")
	t.Setenv("JWT_ISSUER", "https://identity.test")
	t.Setenv("RABBITMQ_URL", "amqp://x")
	addr := useFreePort(t)
	code, _, errOut := exec(t)
	if code != 1 || !strings.Contains(errOut, "kết nối cơ sở dữ liệu") {
		t.Errorf("code = %d, stderr = %q, muốn 1 và nêu kết nối cơ sở dữ liệu", code, errOut)
	}
	if accepts(addr) {
		t.Errorf("server vẫn lắng nghe ở %s", addr)
	}
}

func TestMigrateDoesNotNeedServerConfig(t *testing.T) {
	for _, spelling := range []string{"--migrate", "-migrate", "--migrate=true"} {
		t.Run(spelling, func(t *testing.T) {
			db := pgtest.New(t, "sample")
			t.Setenv("DATABASE_URL", "")
			t.Setenv("RABBITMQ_URL", "")
			t.Setenv("JWT_ISSUER", "")
			t.Setenv("MINIBOX_MIGRATOR_CONNECTION", db.MigratorURL("sample"))
			code, _, errOut := exec(t, spelling)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errOut)
			}
			if strings.Contains(errOut, "DATABASE_URL") || strings.Contains(errOut, "RABBITMQ_URL") || strings.Contains(errOut, "JWT_ISSUER") {
				t.Errorf("stderr nhắc biến của chế độ server: %q", errOut)
			}
			// Migration thật đã chạy: bảng sample_item có trong schema.
			pool, err := pgxpool.New(context.Background(), db.AppURL("sample"))
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			var n int
			if err := pool.QueryRow(context.Background(), "select count(*) from sample.sample_item").Scan(&n); err != nil {
				t.Errorf("migration chưa chạy: %v", err)
			}
			if n != 0 {
				t.Errorf("sample_item = %d dòng, muốn 0 sau migrate", n)
			}
		})
	}
}

func TestMigrateWithoutConnectionFails(t *testing.T) {
	t.Setenv("MINIBOX_MIGRATOR_CONNECTION", "")
	if code, _, errOut := exec(t, "-migrate"); code != 1 || !strings.Contains(errOut, "MINIBOX_MIGRATOR_CONNECTION") {
		t.Errorf("code = %d, stderr = %q", code, errOut)
	}
}

func openPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// serveHealth chạy máy chủ health giả trên cổng ngẫu nhiên và trỏ --healthcheck vào đó.
func serveHealth(t *testing.T, ready func(context.Context) error) (stop func()) {
	t.Helper()
	srv := httptest.NewServer(httpx.Health(ready))
	prev := healthURL
	healthURL = srv.URL + "/health/ready"
	t.Cleanup(func() { healthURL = prev })
	return srv.Close
}

func TestHealthcheck(t *testing.T) {
	for _, k := range requiredEnv {
		t.Setenv(k, "") // không cần cấu hình
	}
	stop := serveHealth(t, nil)
	if code, _, errOut := exec(t, "--healthcheck"); code != 0 {
		t.Fatalf("server chạy: code = %d, stderr = %q", code, errOut)
	}
	stop()
	if code, _, _ := exec(t, "--healthcheck"); code != 1 {
		t.Fatalf("server dừng: code = %d, muốn 1", code)
	}
}

func TestHealthcheckNotReady(t *testing.T) {
	serveHealth(t, func(context.Context) error { return errors.New("db down") })
	if code, _, _ := exec(t, "--healthcheck"); code != 1 {
		t.Fatalf("code = %d, muốn 1", code)
	}
}

// useFreePort trỏ server sang một cổng trống và trả địa chỉ của nó.
func useFreePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	prev := listenAddr
	t.Cleanup(func() { listenAddr = prev })
	listenAddr = l.Addr().String()
	return listenAddr
}

func accepts(addr string) bool {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// receive chờ một giá trị từ ch; hết giờ thì test hỏng.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testWait):
		t.Fatalf("hết %s mà chưa thấy: %s", testWait, what)
		panic("không tới đây")
	}
}

// TestServeStopsBackgroundAfterRequests kiểm lúc dừng: relay còn gửi khi request
// cuối chưa xong, và serve chỉ trả về khi relay đã trả kết nối về pool.
func TestServeStopsBackgroundAfterRequests(t *testing.T) {
	newDB(t)
	captureLogs(t)
	addr, pool := useFreePort(t), openPool(t)

	publishing := make(chan uuid.UUID, 1)
	pub := fakePublisher{publish: func(ctx context.Context, m outbox.Message) error {
		publishing <- m.ID
		<-ctx.Done()
		return ctx.Err()
	}}
	inFlight, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inFlight)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		err  error
		busy int32
	}
	served := make(chan result, 1)
	go func() {
		err := serve(ctx, h, uow.New(pool), pub, idempotency.New(uow.New(pool)), nil)
		served <- result{err, pool.Stat().AcquiredConns()}
	}()
	t.Cleanup(cancel)
	t.Cleanup(releaseOnce)
	testwait.Until(t, testWait, "server nhận kết nối", func() bool { return accepts(addr) })

	status := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err != nil {
			status <- err.Error()
			return
		}
		resp.Body.Close()
		status <- resp.Status
	}()
	receive(t, inFlight, "request đang chạy")
	cancel()
	testwait.Until(t, testWait, "server thôi nhận kết nối", func() bool { return !accepts(addr) })

	event := insertEvent(t, pool, 0)
	if got := receive(t, publishing, "relay gửi sự kiện khi request cuối chưa xong"); got != event {
		t.Errorf("relay gửi %v, muốn %v", got, event)
	}
	releaseOnce()
	if got := receive(t, status, "phản hồi của request cuối"); got != "204 No Content" {
		t.Errorf("request cuối nhận %q, muốn 204", got)
	}
	got := receive(t, served, "serve trả về")
	if got.err != nil || got.busy != 0 {
		t.Errorf("serve trả %v với %d kết nối còn giữ, muốn nil và 0", got.err, got.busy)
	}
}

// signedToken ký một access token ES256 của một nhân viên đã qua MFA và mang quyền của service mẫu.
func signedToken(t *testing.T, key *ecdsa.PrivateKey, issuer string) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": issuer, "aud": []string{testAudience}, "sub": uuid.NewV7().String(), "kind": "staff",
		"auth_time": now.Unix(), "amr": []string{"pwd", "mfa"},
		"perms": map[string][]string{"*": {"sample.item.manage", "sample.item.read"}},
		"iat":   now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	})
	tok.Header["kid"] = authn.KeyID(&key.PublicKey)
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// startJWKS tạo khóa ký và chạy máy chủ JWKS giả công bố khóa đó; trả khóa và URL của máy chủ.
func startJWKS(t *testing.T) (key *ecdsa.PrivateKey, issuerURL string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwks, err := authn.MarshalJWKS(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(jwks)
	}))
	t.Cleanup(srv.Close)
	return key, srv.URL
}

// TestServerWorksWithoutBroker chạy server thật khi RabbitMQ ngừng: vẫn sẵn sàng,
// tạo mặt hàng vẫn thành công, sự kiện nằm chờ, việc dọn vẫn chạy, và log không
// lộ mật khẩu broker.
func TestServerWorksWithoutBroker(t *testing.T) {
	newDB(t)
	pool := openPool(t)
	insertKey(t, pool, uuid.NewV7(), 25*time.Hour)
	insertInbox(t, pool, 31*24*time.Hour)
	insertEvent(t, pool, 8*24*time.Hour)
	brokerAddr := useFreePort(t) // không ai lắng nghe ở đây
	addr := useFreePort(t)

	key, issuerURL := startJWKS(t)
	t.Setenv("JWT_ISSUER", issuerURL)
	t.Setenv("RABBITMQ_URL", fmt.Sprintf("amqp://sample:mat-khau-broker@%s/", brokerAddr))

	logs := captureLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	code := make(chan int, 1)
	go func() { code <- run(ctx, nil, logs, logs) }()
	t.Cleanup(cancel)
	testwait.Until(t, testWait, "server nhận kết nối", func() bool { return accepts(addr) })

	body := `{"name":"Hộp Ánh"}`
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/sample-items", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+signedToken(t, key, issuerURL))
	req.Header.Set("Idempotency-Key", uuid.New().String())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("tạo mặt hàng khi broker ngừng: %s, muốn 201", resp.Status)
	}
	testwait.Until(t, testWait, "relay, Declare và consumer báo lỗi broker", func() bool {
		s := logs.String()
		return strings.Contains(s, "outbox: gửi lô sự kiện lỗi") && strings.Contains(s, "khai exchange lỗi") &&
			strings.Contains(s, "rabbitmq: consumer dừng") && strings.Contains(s, `"queue":"`+consumer.QueueName+`"`)
	})
	ready, err := http.Get("http://" + addr + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK {
		t.Errorf("/health/ready = %s, muốn 200", ready.Status)
	}
	// Khóa của request vừa rồi còn; khóa quá hạn và inbox quá hạn bị dọn.
	testwait.Until(t, testWait, "khóa và inbox quá hạn bị dọn", func() bool {
		return len(queryIDs(t, pool, "SELECT request_key FROM idempotency_key")) == 1 &&
			len(queryIDs(t, pool, "SELECT id FROM inbox")) == 0
	})

	cancel()
	if got := receive(t, code, "server thoát"); got != 0 {
		t.Errorf("mã thoát = %d, muốn 0: %s", got, logs)
	}
	if rows := queryIDs(t, pool, `SELECT id FROM outbox WHERE sent_at IS NULL AND attempt_count = 0`); len(rows) != 1 {
		t.Errorf("sự kiện nằm chờ = %v, muốn đúng 1", rows)
	}
	if count := len(queryIDs(t, pool, `SELECT id FROM outbox`)); count != 1 {
		t.Errorf("outbox = %d dòng, muốn 1 (dòng đã gửi quá hạn bị dọn)", count)
	}
	if strings.Contains(logs.String(), "mat-khau-broker") {
		t.Errorf("log lộ mật khẩu broker: %s", logs)
	}
}

// TestNewProcessorRememberAccount kiểm processor mà binary dùng lưu đúng tài khoản Ánh và nhật ký mang trace của message.
func TestNewProcessorRememberAccount(t *testing.T) {
	newDB(t)
	pool := openPool(t)
	p := newProcessor(uow.New(pool), pool)
	accountID := uuid.NewV7()
	messageID := uuid.NewV7()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	body, err := json.Marshal(identcontracts.AccountRegistered{AccountID: accountID, Kind: "staff", RegisteredAt: at})
	if err != nil {
		t.Fatal(err)
	}
	msg := inbox.Message{
		ID: messageID, Event: identcontracts.AccountRegisteredV1, Body: body,
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}
	if err := p.Process(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	var kind, action, targetKind, traceID string
	var actorNull bool
	var storedID uuid.UUID
	var registeredAt time.Time
	if err := pool.QueryRow(context.Background(), `SELECT id, kind, registered_at FROM known_account`).Scan(&storedID, &kind, &registeredAt); err != nil {
		t.Fatal(err)
	}
	if storedID != accountID || kind != "staff" || !registeredAt.Equal(at) {
		t.Errorf("known_account = %s %s %v, muốn %s staff %v", storedID, kind, registeredAt, accountID, at)
	}
	if err := pool.QueryRow(context.Background(), `SELECT action, target_kind, coalesce(trace_id, ''), actor_account_id IS NULL FROM audit_log WHERE action = 'known_account_remembered'`).Scan(&action, &targetKind, &traceID, &actorNull); err != nil {
		t.Fatal(err)
	}
	if action != "known_account_remembered" || targetKind != "known_account" || traceID != "4bf92f3577b34da6a3ce929d0e0e4736" || !actorNull {
		t.Errorf("nhật ký = %s %s %s actorNull=%v, muốn known_account_remembered/known_account trace và actor null", action, targetKind, traceID, actorNull)
	}
	if ids := queryIDs(t, pool, `SELECT id FROM inbox`); !slices.Equal(ids, []uuid.UUID{messageID}) {
		t.Errorf("inbox = %v, muốn [%s]", ids, messageID)
	}
}
