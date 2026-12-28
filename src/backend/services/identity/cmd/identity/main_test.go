package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/pkg/migrate"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

const (
	adminOrigin = "https://admin.minibox.test"
	testIssuer  = "https://identity.test"
)

// testWait chặn trên cho mọi lần chờ ngoài synctest, để test hỏng thay vì treo.
const testWait = 30 * time.Second

var linkRE = regexp.MustCompile(`^` + regexp.QuoteMeta(adminOrigin) + `/activate#token=[A-Za-z0-9_-]+\n$`)

// newDB dựng DB thật đã migrate và đặt biến cấu hình cho --create-owner.
func newDB(t *testing.T) {
	t.Helper()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(context.Background(), db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", db.AppURL("identity"))
	t.Setenv("ADMIN_ORIGIN", adminOrigin)
}

// newSigner tạo khóa ký mới, trả signer dùng khóa đó và khóa ở dạng PEM.
func newSigner(t *testing.T) (*store.Signer, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	signer, err := store.NewSigner(testIssuer, keyPEM, nil)
	if err != nil {
		t.Fatal(err)
	}
	return signer, keyPEM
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

func TestCreateOwnerPrintsOneLink(t *testing.T) {
	newDB(t)
	code, out, errOut := exec(t, "--create-owner", "--email", "chu@minibox.vn", "--name", "Chủ shop")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut)
	}
	if !linkRE.MatchString(out) {
		t.Errorf("stdout = %q, muốn đúng một dòng link kích hoạt", out)
	}
	tok := out[strings.Index(out, "=")+1 : len(out)-1]
	if strings.Contains(errOut, tok) || strings.Contains(errOut, "/activate") {
		t.Errorf("stderr chứa link hoặc token: %q", errOut)
	}
}

func TestCreateOwnerDefaultName(t *testing.T) {
	newDB(t)
	if code, _, errOut := exec(t, "--create-owner", "--email", "chu.shop@minibox.vn"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut)
	}
	pool := openPool(t)
	var name string
	if err := pool.QueryRow(context.Background(), "select display_name from identity.account").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "chu.shop" {
		t.Errorf("display_name = %q, muốn %q", name, "chu.shop")
	}
}

func TestCreateOwnerAfterActivationFails(t *testing.T) {
	newDB(t)
	if code, _, errOut := exec(t, "--create-owner", "--email", "chu@minibox.vn"); code != 0 {
		t.Fatalf("lần đầu: code = %d, stderr = %q", code, errOut)
	}
	pool := openPool(t)
	if _, err := pool.Exec(context.Background(), "update identity.account set status = 'active'"); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := exec(t, "--create-owner", "--email", "chu@minibox.vn")
	if code != 1 {
		t.Errorf("code = %d, muốn 1", code)
	}
	if out != "" {
		t.Errorf("stdout = %q, muốn rỗng", out)
	}
	if !strings.Contains(errOut, "đã tồn tại") {
		t.Errorf("stderr = %q, muốn nêu lý do", errOut)
	}
}

// TestServerWithoutMFAKey kiểm service không khởi động khi thiếu MFA_ENCRYPTION_KEY.
func TestServerWithoutMFAKey(t *testing.T) {
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY", "MFA_ENCRYPTION_KEY", "RABBITMQ_URL"} {
		t.Setenv(k, "")
	}
	code, _, errOut := exec(t)
	if code != 1 {
		t.Fatalf("code = %d, muốn 1 (stderr %q)", code, errOut)
	}
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY", "MFA_ENCRYPTION_KEY", "RABBITMQ_URL"} {
		if !strings.Contains(errOut, k) {
			t.Errorf("stderr thiếu %s: %q", k, errOut)
		}
	}
}

// TestServerWithoutRabbitMQURL kiểm chỉ thiếu RABBITMQ_URL thì server cũng không khởi động.
func TestServerWithoutRabbitMQURL(t *testing.T) {
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY", "MFA_ENCRYPTION_KEY"} {
		t.Setenv(k, "x")
	}
	t.Setenv("RABBITMQ_URL", "")
	code, _, errOut := exec(t)
	if code != 1 || !strings.Contains(errOut, `"thiếu cấu hình: RABBITMQ_URL"`) {
		t.Errorf("code = %d, stderr = %q, muốn 1 và chỉ nêu RABBITMQ_URL", code, errOut)
	}
}

// TestServerWithWrongMFAKeyLength kiểm service không khởi động khi khóa mã hóa
// MFA không phải base64 đúng 32 byte.
func TestServerWithWrongMFAKeyLength(t *testing.T) {
	for k, v := range map[string]string{
		"DATABASE_URL":       "postgres://x",
		"JWT_ISSUER":         "https://identity.test",
		"JWT_SIGNING_KEY":    "-----BEGIN PRIVATE KEY-----\n-----END PRIVATE KEY-----\n",
		"MFA_ENCRYPTION_KEY": "AAAA", // 3 byte sau khi giải base64
		"RABBITMQ_URL":       "amqp://x",
	} {
		t.Setenv(k, v)
	}
	code, _, errOut := exec(t)
	if code != 1 {
		t.Fatalf("code = %d, muốn 1 (stderr %q)", code, errOut)
	}
	if !strings.Contains(errOut, "MFA_ENCRYPTION_KEY") {
		t.Errorf("stderr = %q, muốn nhắc MFA_ENCRYPTION_KEY", errOut)
	}
}

// TestHandlerRunsWriteOncePerKey kiểm handler mà service thật dùng có nối kho
// khóa chống trùng: khóa Đức hai lần cùng Idempotency-Key đều 204, một dòng nhật ký.
func TestHandlerRunsWriteOncePerKey(t *testing.T) {
	newDB(t)
	ctx, pool, now := context.Background(), openPool(t), time.Now()
	chu := domain.NewAccount(uuid.NewV7(), domain.KindStaff, "chu@minibox.vn", "chu@minibox.vn", "Chủ shop", now)
	duc := domain.NewAccount(uuid.NewV7(), domain.KindStaff, "duc@minibox.vn", "duc@minibox.vn", "Đức", now)
	if err := uow.New(pool).Do(ctx, func(ctx context.Context) error {
		accounts := store.NewAccountRepo(pool)
		return errors.Join(accounts.Add(ctx, chu), accounts.Add(ctx, duc))
	}); err != nil {
		t.Fatal(err)
	}

	signer, _ := newSigner(t)
	cipher, err := store.NewSecretCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(ctx, pool, testIssuer, signer, cipher)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := signer.Issue(app.TokenSubject{Account: *chu, AuthTime: now, Methods: []string{"pwd", "mfa"},
		Permissions: map[string][]string{"*": {domain.PermStaffManage}}})
	if err != nil {
		t.Fatal(err)
	}

	idempotencyKey := uuid.New().String()
	for i := range 2 {
		r := httptest.NewRequest(http.MethodPost, "/staff/"+duc.ID().String()+"/lock", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", idempotencyKey)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("lần %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	var names []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(target_name) FROM audit_log WHERE action = 'staff_locked'`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"Đức"}) {
		t.Errorf("nhật ký khóa = %q, muốn đúng [Đức]", names)
	}
}

func TestMissingConfigNamesVariables(t *testing.T) {
	for _, k := range []string{"DATABASE_URL", "ADMIN_ORIGIN", "JWT_ISSUER", "JWT_SIGNING_KEY"} {
		t.Setenv(k, "")
	}
	code, _, errOut := exec(t, "--create-owner", "--email", "chu@minibox.vn")
	if code != 1 || !strings.Contains(errOut, "DATABASE_URL") || !strings.Contains(errOut, "ADMIN_ORIGIN") {
		t.Errorf("create-owner: code = %d, stderr = %q", code, errOut)
	}
	code, _, errOut = exec(t)
	if code != 1 {
		t.Errorf("server: code = %d, muốn 1", code)
	}
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY"} {
		if !strings.Contains(errOut, k) {
			t.Errorf("server: stderr = %q, thiếu %s", errOut, k)
		}
	}
}

func TestMigrateDoesNotNeedDatabaseURL(t *testing.T) {
	for _, spelling := range []string{"--migrate", "-migrate", "--migrate=true"} {
		t.Run(spelling, func(t *testing.T) {
			db := pgtest.New(t)
			t.Setenv("DATABASE_URL", "")
			t.Setenv("RABBITMQ_URL", "")
			t.Setenv("MINIBOX_MIGRATOR_CONNECTION", db.MigratorURL("identity"))
			code, _, errOut := exec(t, spelling)
			if code != 0 {
				t.Fatalf("code = %d, stderr = %q", code, errOut)
			}
			if strings.Contains(errOut, "DATABASE_URL") {
				t.Errorf("stderr nhắc DATABASE_URL: %q", errOut)
			}
			// Migration thật đã chạy: bảng account có trong schema.
			pool, err := pgxpool.New(context.Background(), db.AppURL("identity"))
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			var n int
			if err := pool.QueryRow(context.Background(), "select count(*) from identity.account").Scan(&n); err != nil {
				t.Errorf("migration chưa chạy: %v", err)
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
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY", "RABBITMQ_URL"} {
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

// TestCreateOwnerWritesAccountRegisteredWithoutRabbitMQ kiểm --create-owner
// chạy được khi RABBITMQ_URL trống và ghi đúng một dòng sự kiện cho chủ shop
// mới; chạy lại lấy link mới vẫn một dòng (F: Task 21 Step 1).
func TestCreateOwnerWritesAccountRegisteredWithoutRabbitMQ(t *testing.T) {
	newDB(t)
	t.Setenv("RABBITMQ_URL", "")
	code, out, errOut := exec(t, "--create-owner", "--email", "chu@minibox.vn", "--name", "Chủ shop")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q, muốn 0 khi RABBITMQ_URL trống", code, errOut)
	}
	if !linkRE.MatchString(out) {
		t.Errorf("stdout = %q, muốn đúng một dòng link kích hoạt", out)
	}
	tok := out[strings.Index(out, "=")+1 : len(out)-1]
	pool := openPool(t)
	rows := readOutboxRows(t, pool)
	if len(rows) != 1 {
		t.Fatalf("outbox = %d dòng, muốn đúng 1 sau tạo chủ shop mới: %+v", len(rows), rows)
	}
	if rows[0].eventName != "identity.AccountRegistered.v1" {
		t.Errorf("event_name = %q, muốn identity.AccountRegistered.v1", rows[0].eventName)
	}
	var evt struct {
		AccountID string `json:"accountId"`
		Kind      string `json:"kind"`
	}
	if err := json.Unmarshal(rows[0].body, &evt); err != nil {
		t.Fatal(err)
	}
	if evt.Kind != "staff" || evt.AccountID == "" {
		t.Errorf("sự kiện = %+v, muốn kind staff và accountId có giá trị", evt)
	}
	for _, secret := range []string{"chu@minibox.vn", "Chủ shop", tok} {
		if strings.Contains(string(rows[0].body), secret) {
			t.Errorf("body chứa %q: %s", secret, rows[0].body)
		}
	}
	// Chạy lại cùng email pending: vẫn một dòng, link mới khác link cũ.
	code, out2, errOut2 := exec(t, "--create-owner", "--email", "CHU@minibox.vn", "--name", "Chủ shop")
	if code != 0 {
		t.Fatalf("chạy lại: code = %d, stderr = %q", code, errOut2)
	}
	if out2 == out {
		t.Errorf("chạy lại phải cấp link mới, stdout không đổi: %q", out2)
	}
	if rows2 := readOutboxRows(t, pool); len(rows2) != 1 {
		t.Fatalf("outbox sau chạy lại = %d dòng, muốn giữ đúng 1: %+v", len(rows2), rows2)
	}
}

type outboxRow struct {
	eventName string
	body      []byte
}

// readOutboxRows đọc mọi dòng outbox theo thứ tự id (mẫu staffOutboxRows).
func readOutboxRows(t *testing.T, pool *pgxpool.Pool) []outboxRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT event_name, body FROM outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxRow
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.eventName, &r.body); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// newStaffRequest thêm chủ shop có đủ quyền và trả request POST /staff của chủ shop tạo Ánh.
func newStaffRequest(t *testing.T, pool *pgxpool.Pool, signer *store.Signer) *http.Request {
	t.Helper()
	now := time.Now()
	// Chủ shop mang đủ quyền và xác thực MFA+step-up qua handler guard:
	// Issue với AuthTime = now và Methods pwd/mfa, token mang quyền toàn hệ thống.
	chu := domain.NewAccount(uuid.NewV7(), domain.KindStaff, "chu-main@minibox.vn", "chu-main@minibox.vn", "Chủ shop", now)
	if err := uow.New(pool).Do(context.Background(), func(ctx context.Context) error {
		return store.NewAccountRepo(pool).Add(ctx, chu)
	}); err != nil {
		t.Fatal(err)
	}
	token, _, err := signer.Issue(app.TokenSubject{Account: *chu, AuthTime: now, Methods: []string{"pwd", "mfa"},
		Permissions: map[string][]string{"*": {domain.PermStaffManage, domain.PermAssignmentManage}}})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"displayName":"Ánh","email":"anh-main@minibox.vn","assignments":[{"roleCode":"warehouse","farms":[],"warehouses":["kho-hn","kho-hcm"]}]}`
	r := httptest.NewRequest(http.MethodPost, "/staff", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", uuid.New().String())
	return r
}

// TestHandlerCreateStaffWritesAccountRegistered kiểm handler mà service thật
// dùng (newHandler) nối EventPublisher vào CreateStaff: tạo Ánh qua HTTP ghi
// đúng một dòng outbox identity.AccountRegistered.v1, body không chứa
// email/tên/token.
func TestHandlerCreateStaffWritesAccountRegistered(t *testing.T) {
	newDB(t)
	ctx, pool := context.Background(), openPool(t)
	signer, _ := newSigner(t)
	cipher, err := store.NewSecretCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(ctx, pool, testIssuer, signer, cipher)
	if err != nil {
		t.Fatal(err)
	}
	r := newStaffRequest(t, pool, signer)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /staff: %d %s", w.Code, w.Body)
	}
	var created struct {
		ID              string `json:"id"`
		ActivationToken string `json:"activationToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.ActivationToken == "" {
		t.Fatalf("body thiếu id/token: %s", w.Body)
	}
	rows := readOutboxRows(t, pool)
	if len(rows) != 1 {
		t.Fatalf("outbox = %d dòng, muốn đúng 1 qua newHandler: %+v", len(rows), rows)
	}
	eventName, outBody := rows[0].eventName, rows[0].body
	if eventName != "identity.AccountRegistered.v1" {
		t.Errorf("event_name = %q, muốn identity.AccountRegistered.v1", eventName)
	}
	var evt struct {
		AccountID string `json:"accountId"`
		Kind      string `json:"kind"`
	}
	if err := json.Unmarshal(outBody, &evt); err != nil {
		t.Fatal(err)
	}
	if evt.AccountID != created.ID || evt.Kind != "staff" {
		t.Errorf("sự kiện = %+v, muốn accountId %s kind staff", evt, created.ID)
	}
	for _, secret := range []string{"anh-main@minibox.vn", "Ánh", created.ActivationToken} {
		if strings.Contains(string(outBody), secret) {
			t.Errorf("body chứa %q: %s", secret, outBody)
		}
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
	tx := uow.New(pool)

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
		err := serve(ctx, h, tx, pub, idempotency.New(tx))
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

// TestServerWorksWithoutBroker chạy server thật khi RabbitMQ ngừng: vẫn sẵn sàng,
// tạo nhân viên vẫn thành công, sự kiện nằm chờ, việc dọn vẫn chạy, và log không
// lộ mật khẩu broker.
func TestServerWorksWithoutBroker(t *testing.T) {
	newDB(t)
	pool := openPool(t)
	insertKey(t, pool, insertAccount(t, pool), 25*time.Hour)
	signer, keyPEM := newSigner(t)
	brokerAddr := useFreePort(t) // không ai lắng nghe ở đây
	addr := useFreePort(t)
	t.Setenv("JWT_ISSUER", testIssuer)
	t.Setenv("JWT_SIGNING_KEY", string(keyPEM))
	t.Setenv("MFA_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("RABBITMQ_URL", fmt.Sprintf("amqp://identity:mat-khau-broker@%s/", brokerAddr))

	logs := captureLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	code := make(chan int, 1)
	go func() { code <- run(ctx, nil, logs, logs) }()
	t.Cleanup(cancel)
	testwait.Until(t, testWait, "server nhận kết nối", func() bool { return accepts(addr) })

	r := newStaffRequest(t, pool, signer)
	r.RequestURI = "" // request của httptest dùng cho server; client không nhận trường này
	r.URL.Scheme, r.URL.Host = "http", addr
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("tạo nhân viên khi broker ngừng: %s, muốn 201", resp.Status)
	}
	testwait.Until(t, testWait, "relay và Declare báo lỗi broker", func() bool {
		s := logs.String()
		return strings.Contains(s, "outbox: gửi lô sự kiện lỗi") && strings.Contains(s, "khai exchange lỗi")
	})
	ready, err := http.Get("http://" + addr + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK {
		t.Errorf("/health/ready = %s, muốn 200", ready.Status)
	}
	// Khóa của request vừa rồi còn; khóa 25 giờ bị dọn.
	testwait.Until(t, testWait, "khóa quá hạn bị dọn", func() bool { return len(queryIDs(t, pool, allKeys)) == 1 })

	cancel()
	if got := receive(t, code, "server thoát"); got != 0 {
		t.Errorf("mã thoát = %d, muốn 0: %s", got, logs)
	}
	if rows := queryIDs(t, pool, `SELECT id FROM outbox WHERE sent_at IS NULL AND attempt_count = 0`); len(rows) != 1 {
		t.Errorf("sự kiện nằm chờ = %v, muốn đúng 1", rows)
	}
	if strings.Contains(logs.String(), "mat-khau-broker") {
		t.Errorf("log lộ mật khẩu broker: %s", logs)
	}
}
