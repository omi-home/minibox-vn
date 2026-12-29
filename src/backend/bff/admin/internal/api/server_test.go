package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
)

const (
	testOrigin  = "https://admin.minibox.test"
	traceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	accessTok   = "AT-secret-access-token"
	refreshTok  = "RT-secret-refresh-token"
	cookieName  = "__Host-minibox_admin"
	userID      = "0193e5a0-0000-7000-8000-000000000001"
	traceHeader = "00-" + traceID + "-00f067aa0ba902b7-01"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

// fakeIdentity là identity giả qua HTTP thật; mỗi route trả theo hàm cấu hình được.
type fakeIdentity struct {
	t            *testing.T
	srv          *httptest.Server
	mu           sync.Mutex
	calls        map[string]int
	traces       []string
	loginAddress []string
	routes       map[string]func(w http.ResponseWriter, r *http.Request)
}

func newFakeIdentity(t *testing.T) *fakeIdentity {
	t.Helper()
	f := &fakeIdentity{t: t, calls: map[string]int{}, routes: map[string]func(http.ResponseWriter, *http.Request){
		"POST /auth/login":   tokenPairHandler(accessTok, refreshTok),
		"POST /auth/refresh": tokenPairHandler("AT-new", "RT-new"),
		"POST /auth/logout":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"POST /auth/activate": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		},
		"GET /me": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+accessTok && r.Header.Get("Authorization") != "Bearer AT-new" {
				problem(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q,"email":"chu@minibox.vn","displayName":"Chủ shop","kind":"staff","mfaEnabled":true,"mfaVerified":true,"permissions":[],"roles":[]}`, userID)
		},
	}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		f.mu.Lock()
		f.calls[key]++
		f.traces = append(f.traces, r.Header.Get("traceparent"))
		if key == "POST /auth/login" {
			f.loginAddress = r.Header.Values("X-Client-Address")
		}
		h := f.routes[key]
		f.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdentity) set(route string, h func(http.ResponseWriter, *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = h
}

func (f *fakeIdentity) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *fakeIdentity) count(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[route]
}

// clientAddress trả các giá trị X-Client-Address của lần gọi login.
func (f *fakeIdentity) clientAddress() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loginAddress
}

func tokenPairHandler(at, rt string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q}`,
			at, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
			rt, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
	}
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"type":"urn:minibox:error:%s","title":%q,"status":%d,"code":%q,"detail":"từ identity"}`,
		code, http.StatusText(status), status, code)
}

func failing(w http.ResponseWriter, _ *http.Request) {
	problem(w, http.StatusInternalServerError, "internal_error")
}

type testEnv struct {
	f     *fakeIdentity
	h     http.Handler
	codec *session.Codec
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	f := newFakeIdentity(t)
	client, err := identity.NewClient(f.srv.URL, identity.WithRequestEditorFn(ForwardTrace))
	if err != nil {
		t.Fatal(err)
	}
	codec, err := session.NewCodec(testKey)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Deps{
		Identity:  client,
		Sessions:  codec,
		Refresher: session.NewRefresher(client, time.Now),
		Origin:    testOrigin,
	})
	return &testEnv{f: f, h: h, codec: codec}
}

// do gửi request tới BFF; mọi response phải có Cache-Control: no-store.
func (e *testEnv) do(t *testing.T, method, path, body string, edit func(*http.Request)) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", testOrigin)
	}
	req.Header.Set("traceparent", traceHeader)
	if edit != nil {
		edit(req)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	res := rec.Result()
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%s %s: Cache-Control = %q, muốn no-store", method, path, cc)
	}
	return res
}

// cookie dựng cookie phiên hợp lệ từ d.
func (e *testEnv) cookie(t *testing.T, d session.Data) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := e.codec.Write(rec, d); err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

func withCookie(c *http.Cookie) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(c) }
}

func freshData() session.Data {
	return session.Data{
		AccessToken:          accessTok,
		AccessTokenExpiresAt: time.Now().Add(5 * time.Minute),
		RefreshToken:         refreshTok,
		SessionExpiresAt:     time.Now().Add(8 * time.Hour),
	}
}

func sessionCookie(res *http.Response) *http.Cookie {
	for _, c := range res.Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	return nil
}

func readBody(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantProblem(t *testing.T, res *http.Response, status int, code string) {
	t.Helper()
	body := readBody(t, res)
	if res.StatusCode != status {
		t.Fatalf("status = %d, muốn %d; body %s", res.StatusCode, status, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if p["code"] != code || p["type"] != "urn:minibox:error:"+code {
		t.Errorf("problem = %v, muốn code %q", p, code)
	}
}

func wantSession(t *testing.T, res *http.Response, state string) map[string]any {
	t.Helper()
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var s map[string]any
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	if s["state"] != state {
		t.Fatalf("state = %v, muốn %q (body %s)", s["state"], state, body)
	}
	return s
}

func wantCleared(t *testing.T, res *http.Response) {
	t.Helper()
	c := sessionCookie(res)
	if c == nil || c.MaxAge >= 0 || c.Value != "" {
		t.Fatalf("cookie phiên không bị xóa: %+v", c)
	}
}

func wantNoSetCookie(t *testing.T, res *http.Response) {
	t.Helper()
	if v := res.Header.Values("Set-Cookie"); len(v) != 0 {
		t.Fatalf("không được đụng cookie, có Set-Cookie %q", v)
	}
}

const loginBody = `{"identifier":"chu@minibox.vn","password":"mật khẩu đủ dài"}`

func TestLoginSetsCookieWithoutLeakingTokens(t *testing.T) {
	e := newEnv(t)
	res := e.do(t, "POST", "/api/auth/login", loginBody, nil)
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	c := sessionCookie(res)
	if c == nil || !c.HttpOnly || !c.Secure {
		t.Fatalf("cookie phiên = %+v", c)
	}
	for _, tok := range []string{accessTok, refreshTok} {
		if strings.Contains(body, tok) {
			t.Errorf("body chứa token")
		}
		for name, vals := range res.Header {
			for _, v := range vals {
				if strings.Contains(v, tok) {
					t.Errorf("header %s chứa token", name)
				}
			}
		}
	}

	// Cookie vừa đặt cho phiên signed_in.
	s := wantSession(t, e.do(t, "GET", "/api/session", "", withCookie(c)), "signed_in")
	u, _ := s["user"].(map[string]any)
	if u["id"] != userID || u["email"] != "chu@minibox.vn" || u["displayName"] != "Chủ shop" || u["kind"] != "staff" {
		t.Errorf("user = %v", u)
	}
	if strings.Contains(fmt.Sprint(s), "AT-") {
		t.Errorf("session chứa token: %v", s)
	}
}

func TestForwardsTraceparent(t *testing.T) {
	e := newEnv(t)
	res := e.do(t, "POST", "/api/auth/login", loginBody, nil)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", res.StatusCode)
	}
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	if len(e.f.traces) != 1 {
		t.Fatalf("traces = %v", e.f.traces)
	}
	parts := strings.Split(e.f.traces[0], "-")
	if len(parts) != 4 || parts[0] != "00" || parts[1] != traceID || len(parts[2]) != 16 {
		t.Errorf("traceparent tới identity = %q, muốn trace id %s", e.f.traces[0], traceID)
	}
}

// meHandler trả hồ sơ /me với các cờ MFA, quyền và hai vai trò cho trước.
func meHandler(mfaVerified bool, mfaEnabled bool, perms []string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+accessTok {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		const roles = `[{"code":"warehouse","name":"Nhân viên kho","farms":[],"warehouses":["kho-hn","kho-hcm"]},{"code":"production","name":"Điều phối sản xuất","farms":["farm-01","farm-02"],"warehouses":[]}]`
		p := func() string {
			b, _ := json.Marshal(perms)
			return string(b)
		}()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%q,"email":"anh@minibox.vn","displayName":"Ánh Đức","kind":"staff","mfaEnabled":%v,"mfaVerified":%v,"permissions":%s,"roles":%s}`,
			userID, mfaEnabled, mfaVerified, p, roles)
	}
}

func TestSessionMFAStates(t *testing.T) {
	cases := []struct {
		name      string
		verified  bool
		enabled   bool
		perms     []string
		wantState string
		wantPerms []string
	}{
		{"chưa xác minh nhưng đã bật MFA", false, true, []string{"identity.staff.read"}, "mfa_required", nil},
		{"chưa bật MFA", false, false, []string{"identity.staff.read"}, "mfa_setup_required", nil},
		{"đã xác minh MFA", true, true, []string{"identity.staff.read", "identity.role.read"}, "signed_in", []string{"identity.staff.read", "identity.role.read"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set("GET /me", meHandler(tc.verified, tc.enabled, tc.perms))
			res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, freshData())))
			wantNoSetCookie(t, res)
			s := wantSession(t, res, tc.wantState)
			if tc.wantState != "signed_in" {
				if _, co := s["user"]; co {
					t.Errorf("trạng thái %s không được kèm user: %v", tc.wantState, s)
				}
			} else {
				u, _ := s["user"].(map[string]any)
				if u == nil {
					t.Fatalf("signed_in thiếu user: %v", s)
				}
				if u["mfaEnabled"] != true {
					t.Errorf("mfaEnabled = %v, muốn true", u["mfaEnabled"])
				}
				gotPerms, _ := u["permissions"].([]any)
				got := make([]string, 0, len(gotPerms))
				for _, p := range gotPerms {
					got = append(got, p.(string))
				}
				if !reflect.DeepEqual(got, tc.wantPerms) {
					t.Errorf("permissions = %v, muốn %v", got, tc.wantPerms)
				}
				wantRoles := []any{
					map[string]any{"code": "warehouse", "name": "Nhân viên kho", "farms": []any{}, "warehouses": []any{"kho-hn", "kho-hcm"}},
					map[string]any{"code": "production", "name": "Điều phối sản xuất", "farms": []any{"farm-01", "farm-02"}, "warehouses": []any{}},
				}
				if !reflect.DeepEqual(u["roles"], wantRoles) {
					t.Errorf("roles = %v, muốn %v", u["roles"], wantRoles)
				}
			}
		})
	}
}

func TestSessionAnonymousWithoutCookie(t *testing.T) {
	e := newEnv(t)
	res := e.do(t, "GET", "/api/session", "", nil)
	if s := wantSession(t, res, "anonymous"); s["user"] != nil {
		t.Errorf("anonymous có user: %v", s)
	}
	if n := e.f.total(); n != 0 {
		t.Errorf("gọi identity %d lần", n)
	}
}

func TestSessionRefreshesStaleAccessToken(t *testing.T) {
	e := newEnv(t)
	d := freshData()
	d.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
	res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
	wantSession(t, res, "signed_in")
	c := sessionCookie(res)
	if c == nil || c.Value == "" {
		t.Fatal("phiên làm mới phải ghi lại cookie")
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần", e.f.count("POST /auth/refresh"))
	}
}

func TestSessionExpiredClearsCookie(t *testing.T) {
	t.Run("quá hạn phiên", func(t *testing.T) {
		e := newEnv(t)
		d := freshData()
		d.AccessTokenExpiresAt = time.Now().Add(-time.Hour)
		d.SessionExpiresAt = time.Now().Add(-time.Minute)
		res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
		wantSession(t, res, "anonymous")
		wantCleared(t, res)
		if n := e.f.total(); n != 0 {
			t.Errorf("gọi identity %d lần", n)
		}
	})
	t.Run("identity từ chối refresh", func(t *testing.T) {
		e := newEnv(t)
		e.f.set("POST /auth/refresh", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "session_expired")
		})
		d := freshData()
		d.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
		res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
		wantSession(t, res, "anonymous")
		wantCleared(t, res)
	})
	t.Run("identity từ chối access token", func(t *testing.T) {
		e := newEnv(t)
		d := freshData()
		d.AccessToken = "AT-lạ"
		res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
		wantSession(t, res, "anonymous")
		wantCleared(t, res)
	})
}

func TestIdentityDownIsUnavailable(t *testing.T) {
	stale := freshData()
	stale.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
	cases := []struct {
		name, route, method, path, body string
		data                            *session.Data
	}{
		{"session: refresh lỗi", "POST /auth/refresh", "GET", "/api/session", "", &stale},
		{"session: me lỗi", "GET /me", "GET", "/api/session", "", ptr(freshData())},
		{"login lỗi", "POST /auth/login", "POST", "/api/auth/login", loginBody, ptr(freshData())},
		{"activate lỗi", "POST /auth/activate", "POST", "/api/auth/activate", `{"token":"tok","password":"mật khẩu đủ dài"}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, failing)
			var edit func(*http.Request)
			if tc.data != nil {
				edit = withCookie(e.cookie(t, *tc.data))
			}
			res := e.do(t, tc.method, tc.path, tc.body, edit)
			wantNoSetCookie(t, res)
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		})
	}

	t.Run("không liên lạc được", func(t *testing.T) {
		e := newEnv(t)
		e.f.srv.Close()
		res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, stale)))
		wantNoSetCookie(t, res)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	})
}

func ptr[T any](v T) *T { return &v }

func TestLogoutClearsCookieEvenWhenIdentityFails(t *testing.T) {
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){
		"identity ok":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"identity lỗi": failing,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set("POST /auth/logout", h)
			res := e.do(t, "POST", "/api/auth/logout", "", withCookie(e.cookie(t, freshData())))
			if res.StatusCode != http.StatusNoContent {
				t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
			}
			wantCleared(t, res)
			if e.f.count("POST /auth/logout") != 1 {
				t.Errorf("logout gọi identity %d lần", e.f.count("POST /auth/logout"))
			}
		})
	}
	t.Run("không liên lạc được", func(t *testing.T) {
		e := newEnv(t)
		e.f.srv.Close()
		res := e.do(t, "POST", "/api/auth/logout", "", withCookie(e.cookie(t, freshData())))
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d", res.StatusCode)
		}
		wantCleared(t, res)
	})
	t.Run("không có cookie", func(t *testing.T) {
		e := newEnv(t)
		res := e.do(t, "POST", "/api/auth/logout", "", nil)
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d", res.StatusCode)
		}
		wantCleared(t, res)
		if n := e.f.total(); n != 0 {
			t.Errorf("gọi identity %d lần", n)
		}
	})
}

func TestKeepsIdentityErrorCodes(t *testing.T) {
	cases := []struct {
		route, path, body string
		status            int
		code              string
	}{
		{"POST /auth/login", "/api/auth/login", loginBody, 401, "invalid_credentials"},
		{"POST /auth/activate", "/api/auth/activate", `{"token":"tok","password":"x"}`, 400, "password_too_short"},
		{"POST /auth/activate", "/api/auth/activate", `{"token":"tok","password":"x"}`, 400, "password_too_long"},
		{"POST /auth/activate", "/api/auth/activate", `{"token":"tok","password":"x"}`, 400, "password_too_common"},
		{"POST /auth/activate", "/api/auth/activate", `{"token":"tok","password":"x"}`, 410, "activation_link_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) { problem(w, tc.status, tc.code) })
			res := e.do(t, "POST", tc.path, tc.body, nil)
			wantNoSetCookie(t, res)
			wantProblem(t, res, tc.status, tc.code)
		})
	}
}

// TestLoginSendsClientAddress kiểm Login gửi X-Client-Address đã tách
// từ X-Forwarded-For tới identity; địa chỉ hỏng thì không gửi header.
func TestLoginSendsClientAddress(t *testing.T) {
	cases := []struct {
		name string
		edit func(*http.Request)
		want []string
	}{
		{
			"phần tử cuối của X-Forwarded-For",
			func(r *http.Request) { r.Header.Set("X-Forwarded-For", "1.1.1.1, 10.0.0.5") },
			[]string{"10.0.0.5"},
		},
		{
			"không có X-Forwarded-For lấy RemoteAddr",
			func(r *http.Request) { r.RemoteAddr = "203.0.113.7:54321" },
			[]string{"203.0.113.7"},
		},
		{
			"giá trị hỏng không gửi header",
			func(r *http.Request) { r.Header.Set("X-Forwarded-For", "không-phải-ip") },
			nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			res := e.do(t, "POST", "/api/auth/login", loginBody, tc.edit)
			if res.StatusCode != http.StatusNoContent {
				t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
			}
			got := e.f.clientAddress()
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("X-Client-Address tới identity = %q, muốn %q", got, tc.want)
			}
		})
	}
}

func TestActivateSucceeds(t *testing.T) {
	e := newEnv(t)
	res := e.do(t, "POST", "/api/auth/activate", `{"token":"tok","password":"mật khẩu đủ dài"}`, nil)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
	}
	wantNoSetCookie(t, res)
}

func TestRejectsInvalidRequests(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"trường lạ", "POST", "/api/auth/login", `{"identifier":"a","password":"b","x":1}`, 400, "invalid_request"},
		{"thiếu trường", "POST", "/api/auth/login", `{"identifier":"a"}`, 400, "invalid_request"},
		{"không phải JSON", "POST", "/api/auth/activate", `{`, 400, "invalid_request"},
		{"quá lớn", "POST", "/api/auth/login", `{"identifier":"a","password":"` + strings.Repeat("x", 9<<10) + `"}`, 413, "request_too_large"},
		{"không có route", "GET", "/api/khong-co", "", 404, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			res := e.do(t, tc.method, tc.path, tc.body, nil)
			wantProblem(t, res, tc.status, tc.code)
			if n := e.f.total(); n != 0 {
				t.Errorf("gọi identity %d lần", n)
			}
		})
	}
}

func TestSessionKeepsRotatedPairWhenMeFails(t *testing.T) {
	cases := map[string]func(http.ResponseWriter, *http.Request){
		"me lỗi": failing,
		"me quá chậm": func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			prev := meTimeout
			meTimeout = 50 * time.Millisecond
			t.Cleanup(func() { meTimeout = prev })
			e := newEnv(t)
			e.f.set("GET /me", h)
			d := freshData()
			d.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
			res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			c := sessionCookie(res)
			if c == nil || c.Value == "" {
				t.Fatalf("cặp token mới phải được ghi vào cookie, có %+v", c)
			}
			if n := len(res.Header.Values("Set-Cookie")); n != 1 {
				t.Errorf("Set-Cookie %d lần", n)
			}
			req := httptest.NewRequest("GET", "/", nil)
			req.AddCookie(c)
			got, ok := e.codec.Read(req)
			if !ok || got.AccessToken != "AT-new" || got.RefreshToken != "RT-new" {
				t.Errorf("cookie = %+v, ok = %v", got, ok)
			}
		})
	}
}

func TestSessionRotatedThenRejectedClearsOnce(t *testing.T) {
	e := newEnv(t)
	e.f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) { problem(w, http.StatusUnauthorized, "unauthorized") })
	d := freshData()
	d.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
	res := e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, d)))
	wantSession(t, res, "anonymous")
	wantCleared(t, res)
	if n := len(res.Header.Values("Set-Cookie")); n != 1 {
		t.Errorf("Set-Cookie %d lần", n)
	}
}

func TestHealthSkipsIdentityAndLog(t *testing.T) {
	e := newEnv(t)
	e.f.srv.Close() // identity ngừng: bff vẫn sống
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	for _, p := range []string{"/health/live", "/health/ready"} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if logs.Len() != 0 {
		t.Errorf("health bị log: %s", logs.String())
	}
}

func TestForwardTraceSkipsWithoutTrace(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	if err := ForwardTrace(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("traceparent"); got != "" {
		t.Fatalf("ctx không có trace nhưng đặt traceparent = %q", got)
	}
}
