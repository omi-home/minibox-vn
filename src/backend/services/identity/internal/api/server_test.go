package api_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/idempotency"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/api"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/store"
)

// mustTestCipher tạo SecretCipher test từ khóa cố định 32 byte.
func mustTestCipher(t *testing.T) *store.SecretCipher {
	t.Helper()
	c, err := store.NewSecretCipher(bytes.Repeat([]byte{11}, 32))
	if err != nil {
		t.Fatalf("NewSecretCipher: %v", err)
	}
	return c
}

const (
	issuer         = "https://identity.test"
	ownerEmail     = "chu@minibox.vn"
	ownerPassword  = "ngựa-vằn-ăn-cỏ-2026"
	problemContent = "application/problem+json"
)

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// syncBuffer là bộ đệm log an toàn khi nhiều goroutine ghi.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type env struct {
	srv           *httptest.Server
	logs          *syncBuffer
	pool          *pgxpool.Pool
	activationTok string
}

// setup dựng môi trường test thật; overrides (nếu có) sửa Deps trước khi
// api.NewHandler được gọi, để test thay một thành phần mà không chép setup.
func setup(t *testing.T, overrides ...func(*api.Deps)) *env {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := store.NewSigner(issuer, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil)
	if err != nil {
		t.Fatal(err)
	}

	tx := uow.New(pool)
	accounts, sessions, hasher, clock := store.NewAccountRepo(pool), store.NewSessionRepo(pool), store.NewArgon2Hasher(), realClock{}
	assignments := store.NewAssignmentRepo()
	limiter := store.NewAttemptRepo()
	mfa := store.NewMFARepo(mustTestCipher(t))
	login, err := command.NewLogin(ctx, tx, accounts, sessions, hasher, signer, clock, assignments, limiter, audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := command.NewCreateOwner(tx, accounts, assignments, store.NewEventPublisher(), clock).Handle(ctx, command.CreateOwnerInput{Email: ownerEmail, DisplayName: "Chủ shop"})
	if err != nil {
		t.Fatal(err)
	}

	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	deps := api.Deps{
		Verifier:          authn.NewVerifierWithKeys(issuer, "minibox", signer),
		Keys:              signer,
		Activate:          command.NewActivate(tx, accounts, hasher, clock),
		Login:             login,
		Refresh:           command.NewRefresh(tx, accounts, sessions, signer, clock, assignments),
		Logout:            command.NewLogout(tx, sessions, clock),
		Me:                query.NewMe(tx, accounts, mfa, assignments),
		EnrollMFA:         command.NewEnrollMFA(tx, accounts, mfa, clock),
		ConfirmMFA:        command.NewConfirmMFA(tx, accounts, sessions, mfa, assignments, limiter, audit.Writer{}, signer, clock),
		VerifyMFA:         command.NewVerifyMFA(tx, accounts, sessions, mfa, assignments, limiter, audit.Writer{}, signer, clock),
		ChangePassword:    command.NewChangePassword(tx, accounts, sessions, hasher, limiter, audit.Writer{}, clock),
		Staff:             query.NewStaff(tx, store.NewStaffReader()),
		CreateStaff:       command.NewCreateStaff(tx, accounts, store.NewRoleRepo(), assignments, store.NewEventPublisher(), audit.Writer{}, clock),
		ChangeAssignments: command.NewChangeAssignments(tx, accounts, store.NewRoleRepo(), assignments, audit.Writer{}, clock),
		LockStaff:         command.NewLockStaff(tx, accounts, sessions, assignments, audit.Writer{}, clock),
		ResetStaff:        command.NewResetStaff(tx, accounts, sessions, mfa, assignments, audit.Writer{}, clock),
		Roles:             query.NewRoles(tx, store.NewRoleReader()),
		ChangeRole:        command.NewChangeRole(tx, store.NewRoleRepo(), audit.Writer{}, clock),
		Audit:             query.NewAudit(tx, store.NewAuditReader()),
		Idempotency:       idempotency.New(tx),
		Ping:              pool.Ping,
	}
	for _, override := range overrides {
		override(&deps)
	}
	h := api.NewHandler(deps)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{srv: srv, logs: logs, pool: pool, activationTok: out.ActivationToken}
}

type result struct {
	status int
	header http.Header
	body   []byte
}

func (r result) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("body không phải JSON: %q", r.body)
	}
	return m
}

// keyedWrite khớp "METHOD đường dẫn" của sáu operation bắt buộc Idempotency-Key.
var keyedWrite = regexp.MustCompile(`^(POST /staff(/[^/]+/(lock|unlock|activation-link))?|PUT /staff/[^/]+/assignments|PUT /roles/[^/]+/permissions)$`)

// do gửi một request; sáu operation ghi được tự gắn một Idempotency-Key mới,
// edits chạy sau cùng nên test đổi hay bỏ được header.
func (e *env) do(t *testing.T, method, path, contentType, token string, body io.Reader, edits ...func(*http.Request)) result {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if keyedWrite.MatchString(method + " " + path) {
		req.Header.Set("Idempotency-Key", uuid.New().String())
	}
	for _, edit := range edits {
		edit(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return result{resp.StatusCode, resp.Header, b}
}

func (e *env) post(t *testing.T, path string, body any) result {
	t.Helper()
	return e.postWithClientAddress(t, path, body, "")
}

// postWithClientAddress gọi một đường dẫn POST kèm header X-Client-Address
// khi address không rỗng.
func (e *env) postWithClientAddress(t *testing.T, path string, body any, address string) result {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if address != "" {
		req.Header.Set("X-Client-Address", address)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return result{resp.StatusCode, resp.Header, respBody}
}

// wantProblem kiểm status, content type, type URN và code của một lỗi RFC 9457.
func wantProblem(t *testing.T, r result, status int, code string) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, muốn %d (body %s)", r.status, status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != problemContent {
		t.Errorf("Content-Type = %q, muốn %q", ct, problemContent)
	}
	m := r.json(t)
	if m["code"] != code || m["type"] != "urn:minibox:error:"+code || int(m["status"].(float64)) != status {
		t.Errorf("problem = %v, muốn code %q", m, code)
	}
	if r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, muốn no-store", r.header.Get("Cache-Control"))
	}
}

func (e *env) activate(t *testing.T) {
	t.Helper()
	r := e.post(t, "/auth/activate", map[string]string{"token": e.activationTok, "password": ownerPassword})
	if r.status != http.StatusNoContent {
		t.Fatalf("activate: %d %s", r.status, r.body)
	}
}

func (e *env) login(t *testing.T) map[string]any {
	t.Helper()
	r := e.post(t, "/auth/login", map[string]string{"identifier": "  CHU@minibox.vn ", "password": ownerPassword})
	if r.status != http.StatusOK {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	return r.json(t)
}

func TestAuthFlow(t *testing.T) {
	e := setup(t)

	r := e.post(t, "/auth/activate", map[string]string{"token": e.activationTok, "password": ownerPassword})
	if r.status != http.StatusNoContent || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("activate: %d %v", r.status, r.header)
	}

	r = e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword})
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	tok := r.json(t)
	access, refresh := tok["accessToken"].(string), tok["refreshToken"].(string)
	if access == "" || refresh == "" || tok["accessTokenExpiresAt"] == nil || tok["sessionExpiresAt"] == nil {
		t.Fatalf("TokenPair thiếu trường: %v", tok)
	}

	r = e.do(t, http.MethodGet, "/me", "", access, nil)
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("me: %d %s", r.status, r.body)
	}
	if me := r.json(t); me["email"] != ownerEmail || me["displayName"] != "Chủ shop" || me["kind"] != "staff" || me["id"] == "" {
		t.Fatalf("me = %v", me)
	}

	r = e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh})
	if r.status != http.StatusOK {
		t.Fatalf("refresh: %d %s", r.status, r.body)
	}
	next := r.json(t)
	newRefresh := next["refreshToken"].(string)
	if newRefresh == refresh {
		t.Fatal("refresh token không đổi sau khi làm mới")
	}

	if r = e.post(t, "/auth/logout", map[string]string{"refreshToken": newRefresh}); r.status != http.StatusNoContent {
		t.Fatalf("logout: %d %s", r.status, r.body)
	}
	wantProblem(t, e.post(t, "/auth/refresh", map[string]string{"refreshToken": newRefresh}), http.StatusUnauthorized, "session_expired")
	if r = e.post(t, "/auth/logout", map[string]string{"refreshToken": newRefresh}); r.status != http.StatusNoContent {
		t.Fatalf("logout lần hai: %d %s", r.status, r.body)
	}

	logs := e.logs.String()
	if !strings.Contains(logs, "/auth/login") {
		t.Fatalf("log không ghi request nào: %q", logs)
	}
	for name, secret := range map[string]string{
		"mật khẩu": ownerPassword, "link kích hoạt": e.activationTok, "access token": access,
		"access token mới": next["accessToken"].(string), "refresh token": refresh, "refresh token mới": newRefresh,
	} {
		if strings.Contains(logs, secret) {
			t.Errorf("log chứa %s", name)
		}
	}
}

func TestErrorsFollowSpec(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)

	cases := []struct {
		name   string
		path   string
		body   any
		status int
		code   string
	}{
		{"activate thiếu trường", "/auth/activate", map[string]string{"token": "x"}, 400, "invalid_request"},
		{"activate mật khẩu ngắn", "/auth/activate", map[string]string{"token": "x", "password": "ngan"}, 400, "password_too_short"},
		{"activate mật khẩu quá dài (129 ký tự)", "/auth/activate", map[string]string{"token": "x", "password": strings.Repeat("ă", 129)}, 400, "password_too_long"},
		{"activate mật khẩu quá phổ biến", "/auth/activate", map[string]string{"token": "x", "password": "password123"}, 400, "password_too_common"},
		{"activate mật khẩu vượt giới hạn hợp đồng", "/auth/activate", map[string]string{"token": "x", "password": strings.Repeat("a", 1025)}, 400, "invalid_request"},
		{"activate link lạ", "/auth/activate", map[string]string{"token": "khong-ton-tai", "password": ownerPassword}, 410, "activation_link_invalid"},
		{"login thiếu mật khẩu", "/auth/login", map[string]string{"identifier": ownerEmail}, 400, "invalid_request"},
		{"login mật khẩu rỗng", "/auth/login", map[string]string{"identifier": ownerEmail, "password": ""}, 400, "invalid_request"},
		{"login sai mật khẩu", "/auth/login", map[string]string{"identifier": ownerEmail, "password": "sai-mat-khau-2026"}, 401, "invalid_credentials"},
		{"login email lạ", "/auth/login", map[string]string{"identifier": "la@minibox.vn", "password": ownerPassword}, 401, "invalid_credentials"},
		{"refresh thiếu token", "/auth/refresh", map[string]string{}, 400, "invalid_request"},
		{"refresh token lạ", "/auth/refresh", map[string]string{"refreshToken": "la"}, 401, "session_expired"},
		{"logout thiếu token", "/auth/logout", map[string]string{}, 400, "invalid_request"},
		{"trường lạ ở login", "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword, "extra": "x"}, 400, "invalid_request"},
		{"trường lạ ở refresh", "/auth/refresh", map[string]string{"refreshToken": tok["refreshToken"].(string), "extra": "x"}, 400, "invalid_request"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { wantProblem(t, e.post(t, c.path, c.body), c.status, c.code) })
	}

	t.Run("body không phải JSON", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodPost, "/auth/login", "application/json", "", strings.NewReader("{")), 400, "invalid_request")
	})
	t.Run("sai content type", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodPost, "/auth/login", "text/plain", "", strings.NewReader(`{"identifier":"a","password":"b"}`)), 400, "invalid_request")
	})
	t.Run("đường dẫn lạ", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodGet, "/khong-co", "", "", nil), 404, "not_found")
	})
	t.Run("me không token", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodGet, "/me", "", "", nil), 401, "unauthorized")
	})
	t.Run("me token hỏng", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodGet, "/me", "", "khong.phai.jwt", nil), 401, "unauthorized")
	})
	t.Run("dùng lại refresh token cũ", func(t *testing.T) {
		old := tok["refreshToken"].(string)
		if r := e.post(t, "/auth/refresh", map[string]string{"refreshToken": old}); r.status != 200 {
			t.Fatalf("refresh: %d %s", r.status, r.body)
		}
		wantProblem(t, e.post(t, "/auth/refresh", map[string]string{"refreshToken": old}), 401, "session_expired")
	})
}

func TestBodyOver8KiBIs413(t *testing.T) {
	e := setup(t)
	big := `{"identifier":"` + strings.Repeat("a", 8<<10) + `","password":"x"}`

	t.Run("có Content-Length", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodPost, "/auth/login", "application/json", "", strings.NewReader(big)), 413, "request_too_large")
	})
	t.Run("không có Content-Length", func(t *testing.T) {
		wantProblem(t, e.do(t, http.MethodPost, "/auth/login", "application/json", "", io.MultiReader(strings.NewReader(big))), 413, "request_too_large")
	})
}

func TestJWKSIsPublicAndCacheable(t *testing.T) {
	e := setup(t)
	r := e.do(t, http.MethodGet, "/.well-known/jwks.json", "", "", nil)
	if r.status != http.StatusOK {
		t.Fatalf("jwks: %d %s", r.status, r.body)
	}
	if cc := r.header.Get("Cache-Control"); cc == "" || strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, muốn cho phép cache", cc)
	}
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(r.body, &set); err != nil || len(set.Keys) != 1 {
		t.Fatalf("JWKS = %s (%v)", r.body, err)
	}
	if _, private := set.Keys[0]["d"]; private || set.Keys[0]["alg"] != "ES256" {
		t.Errorf("khóa = %v", set.Keys[0])
	}
}

func TestHealth(t *testing.T) {
	e := setup(t)
	get := func(p string) int {
		t.Helper()
		res, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if get("/health/live") != 200 || get("/health/ready") != 200 {
		t.Fatal("có database: live và ready phải 200")
	}
	e.pool.Close() // database không còn trả lời
	if got := get("/health/ready"); got != 503 {
		t.Errorf("ready khi database lỗi = %d, muốn 503", got)
	}
	if got := get("/health/live"); got != 200 {
		t.Errorf("live khi database lỗi = %d, muốn 200", got)
	}
	if strings.Contains(e.logs.String(), "/health/") {
		t.Errorf("health bị log: %s", e.logs.String())
	}
}

func TestReadyWithoutDatabase(t *testing.T) {
	h := api.NewHandler(api.Deps{Ping: func(ctx context.Context) error {
		<-ctx.Done() // database treo: phải bị cắt sau 2 giây
		return ctx.Err()
	}})
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/health/ready", nil))
	if rec.Code != 503 || time.Since(start) > 3*time.Second {
		t.Fatalf("%d sau %v", rec.Code, time.Since(start))
	}
}

// TestLoginRateLimitedReturns429 kiểm sai mật khẩu 5 lần thì lần thử tiếp
// theo trả 429 too_many_attempts kèm Retry-After ngay cả khi mật khẩu đúng.
func TestLoginRateLimitedReturns429(t *testing.T) {
	e := setup(t)
	e.activate(t)
	wrong := map[string]string{"identifier": ownerEmail, "password": "sai-mat-khau-2026"}
	for range 5 {
		wantProblem(t, e.post(t, "/auth/login", wrong), http.StatusUnauthorized, "invalid_credentials")
	}
	r := e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword})
	wantProblem(t, r, http.StatusTooManyRequests, "too_many_attempts")
	if got := r.header.Get("Retry-After"); got == "" {
		t.Errorf("429 thiếu header Retry-After")
	}
}

// TestLoginRateLimitByAddress kiểm giới hạn theo địa chỉ: sai 50 lần từ một
// địa chỉ với các identifier khác nhau thì identifier chưa từng sai cũng bị
// trả 429 từ địa chỉ đó, trong khi cùng identifier không kèm header (hoặc
// kèm header không phải IP hợp lệ) vẫn đăng nhập được.
func TestLoginRateLimitByAddress(t *testing.T) {
	e := setup(t)
	e.activate(t)
	const addr = "203.0.113.7"
	for i := range 50 {
		body := map[string]string{"identifier": "la" + strings.Repeat("a", i) + "@minibox.vn", "password": "sai-mat-khau-2026"}
		wantProblem(t, e.postWithClientAddress(t, "/auth/login", body, addr),
			http.StatusUnauthorized, "invalid_credentials")
	}
	// Địa chỉ đã bị khóa: mật khẩu đúng cũng bị chặn trước khi Verify.
	r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, addr)
	wantProblem(t, r, http.StatusTooManyRequests, "too_many_attempts")
	if got := r.header.Get("Retry-After"); got == "" {
		t.Errorf("429 thiếu header Retry-After")
	}
	// Cùng identifier, không header: đếm theo tài khoản chưa đạt ngưỡng nên đăng nhập được.
	if r := e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}); r.status != http.StatusOK {
		t.Fatalf("đăng nhập không header sau khóa IP: %d %s", r.status, r.body)
	}
}

// TestLoginInvalidClientAddressIgnored kiểm header X-Client-Address không
// phải IP hợp lệ bị bỏ qua: request vẫn chạy như không có header, và header
// không hợp lệ giống nhau không tạo khóa theo địa chỉ.
func TestLoginInvalidClientAddressIgnored(t *testing.T) {
	e := setup(t)
	e.activate(t)

	// Mật khẩu đúng kèm header rác: vẫn đăng nhập được.
	r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, "không-phải-ip")
	if r.status != http.StatusOK {
		t.Fatalf("đăng nhập với header rác: %d %s", r.status, r.body)
	}

	// 50 lần sai với cùng header rác: mỗi lần vẫn là 401, lần 51 không bị khóa theo địa chỉ.
	for i := range 50 {
		body := map[string]string{"identifier": "la" + strings.Repeat("a", i) + "@minibox.vn", "password": "sai-mat-khau-2026"}
		wantProblem(t, e.postWithClientAddress(t, "/auth/login", body, "không-phải-ip"),
			http.StatusUnauthorized, "invalid_credentials")
	}
	if r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, "không-phải-ip"); r.status != http.StatusOK {
		t.Fatalf("đăng nhập sau 50 lần sai với header rác: %d %s", r.status, r.body)
	}
}

// TestLoginClientAddressTooLongIs400 kiểm header X-Client-Address dài quá
// 45 ký tự bị bộ kiểm hợp đồng chặn bằng 400 invalid_request, vì header do
// BFF đặt chứ không phải do người dùng.
func TestLoginClientAddressTooLongIs400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	long := strings.Repeat("1", 46)
	wantProblem(t, e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, long),
		http.StatusBadRequest, "invalid_request")
}

// TestLoginIPv4MappedSharesCounter kiểm địa chỉ IPv4-mapped dùng chung bộ
// đếm theo địa chỉ với dạng IPv4 tương ứng.
func TestLoginIPv4MappedSharesCounter(t *testing.T) {
	e := setup(t)
	e.activate(t)
	for i := range 49 {
		body := map[string]string{"identifier": "ma" + strings.Repeat("a", i) + "@minibox.vn", "password": "sai-mat-khau-2026"}
		wantProblem(t, e.postWithClientAddress(t, "/auth/login", body, "203.0.113.7"),
			http.StatusUnauthorized, "invalid_credentials")
	}
	// Lần sai thứ 50 gửi dạng mapped vẫn tính vào cùng bộ đếm.
	wantProblem(t, e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": "sai-mat-khau-2026"}, "::ffff:203.0.113.7"),
		http.StatusUnauthorized, "invalid_credentials")
	// Địa chỉ đã bị khóa: dạng IPv4 thường cũng bị chặn.
	r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, "203.0.113.7")
	wantProblem(t, r, http.StatusTooManyRequests, "too_many_attempts")
}

// TestLoginIPv6PrefixSharesCounter kiểm hai địa chỉ IPv6 cùng tiền tố /64
// dùng chung bộ đếm theo địa chỉ, còn địa chỉ ở /64 khác thì riêng.
func TestLoginIPv6PrefixSharesCounter(t *testing.T) {
	e := setup(t)
	e.activate(t)
	for i := range 49 {
		body := map[string]string{"identifier": "v6" + strings.Repeat("a", i) + "@minibox.vn", "password": "sai-mat-khau-2026"}
		wantProblem(t, e.postWithClientAddress(t, "/auth/login", body, "2001:db8:1:1::1"),
			http.StatusUnauthorized, "invalid_credentials")
	}
	// Cùng /64, địa chỉ khác: lần sai thứ 50 làm khóa cả /64.
	wantProblem(t, e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": "sai-mat-khau-2026"}, "2001:db8:1:1:abcd::9"),
		http.StatusUnauthorized, "invalid_credentials")
	r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, "2001:db8:1:1::2")
	wantProblem(t, r, http.StatusTooManyRequests, "too_many_attempts")
	if got := r.header.Get("Retry-After"); got == "" {
		t.Errorf("429 thiếu header Retry-After")
	}
	// /64 khác vẫn đăng nhập được.
	if r := e.postWithClientAddress(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}, "2001:db8:1:2::1"); r.status != http.StatusOK {
		t.Fatalf("đăng nhập từ /64 khác: %d %s", r.status, r.body)
	}
}

// outboxBodyRow là một dòng outbox đọc bằng pool riêng của env.
type outboxBodyRow struct {
	event string
	body  []byte
}

// outboxRows đọc mọi dòng outbox theo thứ tự id.
func (e *env) outboxRows(t *testing.T) []outboxBodyRow {
	t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT event_name, body FROM outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxBodyRow
	for rows.Next() {
		var r outboxBodyRow
		if err := rows.Scan(&r.event, &r.body); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCreateStaffViaAPIWritesOneAccountRegistered kiểm POST /staff thành công
// qua wiring thật của api: outbox có dòng của chủ shop (setup tạo, Task 21) và
// đúng một dòng identity.AccountRegistered.v1 cho nhân viên vừa tạo, kind staff,
// không chứa email/tên/token của nhân viên đó. Tổng hai dòng, so cả nội dung.
func TestCreateStaffViaAPIWritesOneAccountRegistered(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)
	r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Ánh",
		"email":       "anh-api@minibox.vn",
		"assignments": []map[string]any{
			assignmentJSON("warehouse", []string{}, []string{"kho-hn", "kho-hcm"}),
		},
	})
	id, token := wantCreatedStaff(t, r)
	rows := e.outboxRows(t)
	if len(rows) != 2 {
		t.Fatalf("outbox = %d dòng, muốn đúng 2 (chủ shop từ setup + nhân viên vừa tạo): %+v", len(rows), rows)
	}
	for i, row := range rows {
		if row.event != "identity.AccountRegistered.v1" {
			t.Errorf("dòng %d event_name = %q, muốn identity.AccountRegistered.v1", i, row.event)
		}
	}
	var evt struct {
		AccountID    string `json:"accountId"`
		Kind         string `json:"kind"`
		RegisteredAt string `json:"registeredAt"`
	}
	// Dòng nhân viên là dòng khớp id vừa tạo; dòng còn lại là chủ shop khác id.
	var staffRow, ownerRow outboxBodyRow
	for _, row := range rows {
		var e1 struct {
			AccountID string `json:"accountId"`
		}
		if err := json.Unmarshal(row.body, &e1); err != nil {
			t.Fatal(err)
		}
		if e1.AccountID == id {
			staffRow = row
		} else {
			ownerRow = row
		}
	}
	if staffRow.body == nil || ownerRow.body == nil {
		t.Fatalf("outbox thiếu dòng nhân viên hoặc chủ shop: %+v", rows)
	}
	if err := json.Unmarshal(staffRow.body, &evt); err != nil {
		t.Fatal(err)
	}
	if evt.AccountID != id || evt.Kind != "staff" || evt.RegisteredAt == "" {
		t.Errorf("sự kiện nhân viên = %+v, muốn accountId %s kind staff registeredAt có giá trị", evt, id)
	}
	body := string(staffRow.body)
	for _, secret := range []string{"anh-api@minibox.vn", "Ánh", token} {
		if strings.Contains(body, secret) {
			t.Errorf("body nhân viên chứa %q: %s", secret, body)
		}
	}
	// Dòng chủ shop không mang id nhân viên và không chứa bí mật của nhân viên.
	var ownerEvt struct {
		AccountID string `json:"accountId"`
		Kind      string `json:"kind"`
	}
	if err := json.Unmarshal(ownerRow.body, &ownerEvt); err != nil {
		t.Fatal(err)
	}
	if ownerEvt.AccountID == "" || ownerEvt.AccountID == id || ownerEvt.Kind != "staff" {
		t.Errorf("sự kiện chủ shop = %+v, muốn accountId khác nhân viên và kind staff", ownerEvt)
	}
}

// TestEnrollMfaWithoutBody kiểm enroll không body và không content type vẫn
// trả 200 kèm secret và otpauthUri.
func TestEnrollMfaWithoutBody(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	r := e.do(t, http.MethodPost, "/auth/mfa/enroll", "", tok["accessToken"].(string), nil)
	if r.status != http.StatusOK {
		t.Fatalf("enroll không body: %d %s", r.status, r.body)
	}
	body := r.json(t)
	secret, _ := body["secret"].(string)
	uri, _ := body["otpauthUri"].(string)
	if secret == "" || uri == "" {
		t.Fatalf("enroll thiếu secret/otpauthUri: %v", body)
	}
}
