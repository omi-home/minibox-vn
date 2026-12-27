package api

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
)

// newForwardServer dựng server gọi thẳng authorized/forward trên newEnv sẵn có.
func newForwardServer(t *testing.T) (*server, *fakeIdentity, *session.Codec) {
	t.Helper()
	e := newEnv(t)
	client, err := identity.NewClient(e.f.srv.URL, identity.WithRequestEditorFn(ForwardTrace))
	if err != nil {
		t.Fatal(err)
	}
	s := &server{deps: Deps{
		Identity:  client,
		Sessions:  e.codec,
		Refresher: session.NewRefresher(client, time.Now),
		Origin:    testOrigin,
	}}
	return s, e.f, e.codec
}

// callMe là lời gọi identity mẫu cho forward: GET /me kèm bearer.
func callMe(s *server) func(context.Context, identity.RequestEditorFn) (*http.Response, error) {
	return func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.GetMe(ctx, bearer)
	}
}

// writeMe ghi lại Me đọc được từ resp như handler thật sẽ làm.
func writeMe(w http.ResponseWriter) func(*http.Response) error {
	return func(resp *http.Response) error {
		var me identity.Me
		if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		return json.NewEncoder(w).Encode(me)
	}
}

// forwardDo chạy forward với request tùy chọn chứa cookie d (nil thì không có cookie);
// writeFor dựng hàm ghi theo ResponseWriter thật của request.
func forwardDo(t *testing.T, s *server, codec *session.Codec, d *session.Data,
	call func(context.Context, identity.RequestEditorFn) (*http.Response, error),
	writeFor func(http.ResponseWriter) func(*http.Response) error) *http.Response {
	t.Helper()
	e := &testEnv{codec: codec}
	req := httptest.NewRequest(http.MethodGet, "/api/staff", nil)
	if d != nil {
		req.AddCookie(e.cookie(t, *d))
	}
	rw := httptest.NewRecorder()
	s.forward(rw, req, call, writeFor(rw))
	return rw.Result()
}

// randomToken sinh token ngẫu nhiên n ký tự để cookie nén vẫn vượt 4096 byte.
func randomToken(t *testing.T, n int) string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	b := make([]byte, n)
	for i := range b {
		var one [1]byte
		if _, err := io.ReadFull(randReader{}, one[:]); err != nil {
			t.Fatal(err)
		}
		b[i] = alphabet[int(one[0])%len(alphabet)]
	}
	return string(b)
}

type randReader struct{}

func (randReader) Read(p []byte) (int, error) { return cryptorand.Read(p) }

func staleData() session.Data {
	d := freshData()
	d.AccessTokenExpiresAt = time.Now().Add(-time.Minute)
	return d
}

// assertNewSessionCookie kiểm cookie trong res là phiên đã làm mới (AT-new/RT-new), không phải cookie xóa.
func assertNewSessionCookie(t *testing.T, codec *session.Codec, res *http.Response) {
	t.Helper()
	if n := len(res.Header.Values("Set-Cookie")); n != 1 {
		t.Fatalf("Set-Cookie xuất hiện %d lần, muốn 1", n)
	}
	c := sessionCookie(res)
	if c == nil || c.Value == "" {
		t.Fatalf("cookie phiên mới trống: %+v", c)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(c)
	got, ok := codec.Read(req)
	if !ok || got.AccessToken != "AT-new" || got.RefreshToken != "RT-new" {
		t.Fatalf("cookie = %+v, ok = %v; muốn phiên đã làm mới", got, ok)
	}
}

func TestForwardRequiresSession(t *testing.T) {
	t.Run("không có cookie", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		called := false
		call := func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
			called = true
			return callMe(s)(ctx, bearer)
		}
		res := forwardDo(t, s, codec, nil, call, writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "session_expired")
		if called {
			t.Error("không được gọi identity khi thiếu phiên")
		}
		if n := f.total(); n != 0 {
			t.Errorf("gọi identity %d lần", n)
		}
	})
	t.Run("phiên hết hạn theo đồng hồ", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		d := staleData()
		d.SessionExpiresAt = time.Now().Add(-time.Minute)
		called := false
		call := func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
			called = true
			return callMe(s)(ctx, bearer)
		}
		res := forwardDo(t, s, codec, &d, call, writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "session_expired")
		wantCleared(t, res)
		if called {
			t.Error("không được gọi identity khi phiên hết hạn")
		}
		if n := f.total(); n != 0 {
			t.Errorf("gọi identity %d lần, muốn 0 (kể cả refresh)", n)
		}
	})
	t.Run("identity từ chối refresh", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("POST /auth/refresh", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "session_expired")
		})
		d := staleData()
		called := false
		call := func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
			called = true
			return callMe(s)(ctx, bearer)
		}
		res := forwardDo(t, s, codec, &d, call, writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "session_expired")
		wantCleared(t, res)
		if called {
			t.Error("không được gọi identity khi refresh bị từ chối")
		}
	})
	t.Run("refresh lỗi liên lạc: 503 không đụng cookie", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("POST /auth/refresh", failing)
		d := staleData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("refresh trả token quá dài: ghi cookie lỗi thành 500", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		longToken := randomToken(t, 20000)
		f.set("POST /auth/refresh", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":"RT-new","sessionExpiresAt":%q}`,
				longToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
				time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
		})
		// /me chấp nhận mọi bearer để lỗi ghi cookie lộ ra trước khi gọi identity.
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q,"email":"chu@minibox.vn","displayName":"Chủ shop","kind":"staff"}`, userID)
		})
		d := staleData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusInternalServerError, "internal_error")
		wantNoSetCookie(t, res)
	})
}

func TestForwardRefreshKeepsNewCookieWhenLaterStepFails(t *testing.T) {
	t.Run("identity lỗi sau refresh", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		var gotAuth string
		f.set("GET /me", func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			problem(w, http.StatusInternalServerError, "internal_error")
		})
		d := staleData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		assertNewSessionCookie(t, codec, res)
		if gotAuth != "Bearer AT-new" {
			t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", gotAuth)
		}
	})
}

// TestForwardStepUpKeepsCookie kiểm identity trả 401 step_up_required thì giữ cookie và trả nguyên mã.
func TestForwardStepUpKeepsCookie(t *testing.T) {
	t.Run("token tươi: không đụng cookie", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "step_up_required")
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "step_up_required")
		wantNoSetCookie(t, res)
	})
	t.Run("token sắp hết hạn: cookie mới vẫn được giữ", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "step_up_required")
		})
		d := staleData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "step_up_required")
		assertNewSessionCookie(t, codec, res)
	})
}

func TestForwardOther401ClearsCookie(t *testing.T) {
	t.Run("token tươi", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "unauthorized")
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "unauthorized")
		wantCleared(t, res)
	})
	t.Run("vừa làm mới xong vẫn chỉ xóa một lần", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusUnauthorized, "unauthorized")
		})
		d := staleData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusUnauthorized, "unauthorized")
		wantCleared(t, res)
		if n := len(res.Header.Values("Set-Cookie")); n != 1 {
			t.Errorf("Set-Cookie %d lần, muốn đúng lần xóa", n)
		}
	})
}

func TestForwardKeepsErrorCodes(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "staff_not_found"},
		{http.StatusConflict, "role_immutable"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%d %s", tc.status, tc.code), func(t *testing.T) {
			s, f, codec := newForwardServer(t)
			f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
				problem(w, tc.status, tc.code)
			})
			d := freshData()
			res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
			wantProblem(t, res, tc.status, tc.code)
			wantNoSetCookie(t, res)
		})
	}
}

// TestLogin429KeepsRetryAfter kiểm Login qua relay giữ Retry-After của identity như forward.
func TestLogin429KeepsRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.f.set("POST /auth/login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "61")
		problem(w, http.StatusTooManyRequests, "too_many_attempts")
	})
	res := e.do(t, "POST", "/api/auth/login", loginBody, nil)
	wantProblem(t, res, http.StatusTooManyRequests, "too_many_attempts")
	if got := res.Header.Get("Retry-After"); got != "61" {
		t.Errorf("Retry-After = %q, muốn 61", got)
	}
}

func TestForward429KeepsRetryAfter(t *testing.T) {
	s, f, codec := newForwardServer(t)
	f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "61")
		problem(w, http.StatusTooManyRequests, "too_many_attempts")
	})
	d := freshData()
	res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
	wantProblem(t, res, http.StatusTooManyRequests, "too_many_attempts")
	if got := res.Header.Get("Retry-After"); got != "61" {
		t.Errorf("Retry-After = %q, muốn 61", got)
	}
	wantNoSetCookie(t, res)
}

func TestForward5xxBecomes503(t *testing.T) {
	t.Run("identity trả 5xx", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			problem(w, http.StatusBadGateway, "bad_gateway")
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("không liên lạc được", func(t *testing.T) {
		s, _, codec := newForwardServer(t)
		d := freshData()
		call := func(context.Context, identity.RequestEditorFn) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}
		res := forwardDo(t, s, codec, &d, call, writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
}

// trackedReadCloser đếm lần đóng và số byte đã đọc để kiểm forward đóng body gốc.
type trackedReadCloser struct {
	io.Reader
	closed bool
}

func (c *trackedReadCloser) Close() error { c.closed = true; return nil }

// TestForwardClosesOriginalBody kiểm forward đóng resp.Body gốc dù đã thay bằng reader mới.
func TestForwardClosesOriginalBody(t *testing.T) {
	s, _, codec := newForwardServer(t)
	body := &trackedReadCloser{Reader: strings.NewReader(`{"id":"0193e5a0-0000-7000-8000-000000000001","email":"chu@minibox.vn","displayName":"Chủ shop","kind":"staff"}`)}
	call := func(context.Context, identity.RequestEditorFn) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
	}
	d := freshData()
	res := forwardDo(t, s, codec, &d, call, writeMe)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
	}
	if !body.closed {
		t.Error("forward không đóng resp.Body gốc")
	}
	// Lỗi đọc giữa chừng vẫn thành 503 với nguyên nhân gốc trong log và đóng body.
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(prev)
	errBody := &failingReadCloser{}
	callErr := func(context.Context, identity.RequestEditorFn) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: errBody}, nil
	}
	res = forwardDo(t, s, codec, &d, callErr, writeMe)
	wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	if !errBody.closed {
		t.Error("forward không đóng body lỗi")
	}
	if !strings.Contains(logs.String(), "connection reset") {
		t.Errorf("log không chứa nguyên nhân gốc: %s", logs.String())
	}
}

// failingReadCloser luôn trả lỗi đọc.
type failingReadCloser struct{ closed bool }

func (*failingReadCloser) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (c *failingReadCloser) Close() error           { c.closed = true; return nil }

func TestForwardBodyLimitAndSuccess(t *testing.T) {
	t.Run("body thành công được chuyển tiếp", func(t *testing.T) {
		s, _, codec := newForwardServer(t)
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status = %d; body %s", res.StatusCode, readBody(t, res))
		}
		var me identity.Me
		if err := json.NewDecoder(res.Body).Decode(&me); err != nil {
			t.Fatal(err)
		}
		if me.Email != "chu@minibox.vn" {
			t.Errorf("me = %+v", me)
		}
		wantNoSetCookie(t, res)
	})
	t.Run("200 body không phải JSON: write lỗi thành 503", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `không phải json`)
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("200 thiếu byte theo Content-Length: đọc lỗi thành 503", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, `{"id":"x"}`)
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("body lỗi vượt 64 KiB: thành 503", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			// JSON hợp lệ có code nhưng phần đệm làm body vượt 64 KiB.
			_, _ = io.WriteString(w, `{"code":"forbidden","detail":"x","pad":"`+strings.Repeat("x", (64<<10))+`"}`)
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("404 body rỗng không có code: thành 503", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{}`)
		})
		d := freshData()
		res := forwardDo(t, s, codec, &d, callMe(s), writeMe)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
	})
	t.Run("body vượt 1 MiB bị chặn trước write", func(t *testing.T) {
		s, f, codec := newForwardServer(t)
		f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, strings.Repeat("x", (1<<20)+1))
		})
		d := freshData()
		called := false
		write := func(http.ResponseWriter) func(*http.Response) error {
			return func(resp *http.Response) error {
				called = true
				return nil
			}
		}
		res := forwardDo(t, s, codec, &d, callMe(s), write)
		wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
		wantNoSetCookie(t, res)
		if called {
			t.Error("write không được gọi khi body vượt giới hạn")
		}
	})
}

// tokenCommand là một endpoint gửi refresh token của phiên tới identity.
type tokenCommand struct {
	name, path, body, route string
	wantStatus              int
	newPair                 bool // identity trả access token mới cho cùng refresh token
}

var tokenCommands = []tokenCommand{
	{"confirm", "/api/auth/mfa/confirm", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/confirm", http.StatusOK, true},
	{"verify", "/api/auth/mfa/verify", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/verify", http.StatusNoContent, true},
	{"password", pathPassword, passwordBody(currentPassword, newPassword), routePassword, http.StatusNoContent, false},
}

// rotatingIdentity giả lập luật xoay của identity: refresh đổi refreshTok thành RT-new,
// lệnh gửi token đã xoay nhận 401 session_expired, lệnh thành công giữ nguyên refresh token.
type rotatingIdentity struct {
	mu      sync.Mutex
	current string
	got     []string // refresh token các lệnh đã gửi
	auth    []string // Authorization các lệnh đã gửi
}

// pause chặn một handler: báo entered rồi chờ release.
type pause struct{ entered, release chan struct{} }

func newPause(t *testing.T) *pause {
	t.Helper()
	p := &pause{entered: make(chan struct{}, 1), release: make(chan struct{})}
	t.Cleanup(p.open)
	return p
}

func (p *pause) wait() {
	if p != nil {
		p.entered <- struct{}{}
		<-p.release
	}
}

// open thả handler; gọi lại lần nữa không sao. Chỉ goroutine của test được gọi.
func (p *pause) open() {
	select {
	case <-p.release:
	default:
		close(p.release)
	}
}

func (p *pause) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-p.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("identity không nhận được lệnh gọi")
	}
}

// newRotatingIdentity đặt identity giả xoay token lên e; refresh và command (có thể nil) chặn
// response sau khi identity đã xử lý xong token.
func newRotatingIdentity(e *testEnv, tc tokenCommand, refresh, command *pause) *rotatingIdentity {
	id := &rotatingIdentity{current: refreshTok}
	e.f.set("POST /auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		var body identity.RefreshRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		id.mu.Lock()
		ok := body.RefreshToken == id.current
		if ok {
			id.current = "RT-new"
		}
		id.mu.Unlock()
		refresh.wait()
		if !ok {
			problem(w, http.StatusUnauthorized, "session_expired")
			return
		}
		tokenPairHandler("AT-new", "RT-new")(w, r)
	})
	e.f.set(tc.route, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RefreshToken string `json:"refreshToken"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		id.mu.Lock()
		ok := body.RefreshToken == id.current
		id.got = append(id.got, body.RefreshToken)
		id.auth = append(id.auth, r.Header.Get("Authorization"))
		id.mu.Unlock()
		command.wait()
		if !ok {
			problem(w, http.StatusUnauthorized, "session_expired")
			return
		}
		writeCommandSuccess(w, tc, mfaAccessToken, body.RefreshToken)
	})
	e.f.set("GET /me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%q,"email":"duc@minibox.vn","displayName":"Đức","kind":"staff","mfaEnabled":true,"mfaVerified":true,"permissions":[],"roles":[]}`, userID)
	})
	return id
}

// writeCommandSuccess ghi response thành công của identity cho lệnh tc.
func writeCommandSuccess(w http.ResponseWriter, tc tokenCommand, at, rt string) {
	if !tc.newPair {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rec := httptest.NewRecorder()
	tokenPairHandler(at, rt)(rec, nil)
	pair := rec.Body.String()
	w.Header().Set("Content-Type", "application/json")
	if tc.name == "confirm" {
		codes, _ := json.Marshal(recoveryCodes)
		fmt.Fprintf(w, `{"recoveryCodes":%s,"tokens":%s}`, codes, pair)
		return
	}
	_, _ = io.WriteString(w, pair)
}

// start chạy một request trong goroutine riêng và trả response qua kênh.
func (e *testEnv) start(t *testing.T, method, path, body string, c *http.Cookie) <-chan *http.Response {
	t.Helper()
	ch := make(chan *http.Response, 1)
	go func() { ch <- e.do(t, method, path, body, withCookie(c)) }()
	return ch
}

func receive(t *testing.T, ch <-chan *http.Response) *http.Response {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(5 * time.Second):
		t.Fatal("request không kết thúc")
		return nil
	}
}

// wantTokens kiểm res đặt đúng một cookie phiên mang cặp token at, rt.
func wantTokens(t *testing.T, e *testEnv, res *http.Response, at, rt string) {
	t.Helper()
	if n := len(res.Header.Values("Set-Cookie")); n != 1 {
		t.Fatalf("Set-Cookie xuất hiện %d lần, muốn 1", n)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionCookie(res))
	got, ok := e.codec.Read(req)
	if !ok || got.AccessToken != at || got.RefreshToken != rt {
		t.Fatalf("cookie = %+v, ok = %v; muốn %s/%s", got, ok, at, rt)
	}
}

// TestTokenCommandDuringRefresh kiểm tab khác đã xoay token ở identity nhưng chưa nhận response:
// lệnh dùng phiên mới, không tab nào bị đăng xuất.
func TestTokenCommandDuringRefresh(t *testing.T) {
	for _, tc := range tokenCommands {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			p := newPause(t)
			id := newRotatingIdentity(e, tc, p, nil)
			stale, fresh := e.cookie(t, staleData()), e.cookie(t, freshData())
			other := e.start(t, "GET", "/api/session", "", stale)
			p.waitEntered(t)
			command := e.start(t, "POST", tc.path, tc.body, fresh)
			p.open()

			res := receive(t, command)
			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, muốn %d; body %s", res.StatusCode, tc.wantStatus, readBody(t, res))
			}
			wantAT := "AT-new"
			if tc.newPair {
				wantAT = mfaAccessToken
			}
			wantTokens(t, e, res, wantAT, "RT-new")
			if len(id.got) != 1 || id.got[0] != "RT-new" {
				t.Errorf("identity nhận refresh token %q, muốn đúng một lần RT-new", id.got)
			}
			if tc.name == "password" && id.auth[0] != "Bearer AT-new" {
				t.Errorf("Authorization = %q, muốn access token của phiên mới", id.auth[0])
			}
			otherRes := receive(t, other)
			wantSession(t, otherRes, "signed_in")
			wantTokens(t, e, otherRes, "AT-new", "RT-new")
		})
	}
}

// TestRefreshDuringTokenCommand kiểm tab khác cần làm mới khi lệnh đang chạy: hai response
// giữ cùng refresh token nên tới trình duyệt theo thứ tự nào cũng được.
func TestRefreshDuringTokenCommand(t *testing.T) {
	for _, tc := range tokenCommands {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			p := newPause(t)
			newRotatingIdentity(e, tc, nil, p)
			stale, fresh := e.cookie(t, staleData()), e.cookie(t, freshData())
			command := e.start(t, "POST", tc.path, tc.body, fresh)
			p.waitEntered(t)
			other := e.start(t, "GET", "/api/session", "", stale)
			p.open()

			res, otherRes := receive(t, command), receive(t, other)
			if res.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, muốn %d; body %s", res.StatusCode, tc.wantStatus, readBody(t, res))
			}
			wantSession(t, otherRes, "signed_in")
			if !tc.newPair {
				// Lệnh không trả cặp mới: tab kia tự làm mới, lệnh không ghi đè cookie.
				wantNoSetCookie(t, res)
				wantTokens(t, e, otherRes, "AT-new", "RT-new")
				return
			}
			wantTokens(t, e, res, mfaAccessToken, refreshTok)
			wantTokens(t, e, otherRes, mfaAccessToken, refreshTok)
			if n := e.f.count("POST /auth/refresh"); n != 0 {
				t.Errorf("refresh gọi %d lần, muốn 0", n)
			}
		})
	}
}

// TestTokenCommandFailureKeepsNewSession kiểm lệnh dùng phiên đã xoay mà lỗi: cookie vẫn
// chuyển sang RT-new, trừ 401 thật của identity thì xóa.
func TestTokenCommandFailureKeepsNewSession(t *testing.T) {
	reject := func(status int, code string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { problem(w, status, code) }
	}
	cases := []struct {
		name       string
		handler    func(http.ResponseWriter, *http.Request)
		wantStatus int
		wantCode   string
	}{
		{"400", reject(http.StatusBadRequest, "mfa_code_invalid"), http.StatusBadRequest, "mfa_code_invalid"},
		{"429", reject(http.StatusTooManyRequests, "too_many_attempts"), http.StatusTooManyRequests, "too_many_attempts"},
		{"503", reject(http.StatusServiceUnavailable, "service_unavailable"), http.StatusServiceUnavailable, "service_unavailable"},
		{"mất mạng", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, http.StatusServiceUnavailable, "service_unavailable"},
		{"401", reject(http.StatusUnauthorized, "session_expired"), http.StatusUnauthorized, "session_expired"},
	}
	for _, tc := range tokenCommands {
		for _, c := range cases {
			t.Run(tc.name+" "+c.name, func(t *testing.T) {
				e := newEnv(t)
				newRotatingIdentity(e, tc, nil, nil)
				e.f.set(tc.route, c.handler)
				wantSession(t, e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, staleData()))), "signed_in")

				res := e.do(t, "POST", tc.path, tc.body, withCookie(e.cookie(t, freshData())))
				wantProblem(t, res, c.wantStatus, c.wantCode)
				if c.wantStatus == http.StatusUnauthorized {
					wantCleared(t, res)
					if n := len(res.Header.Values("Set-Cookie")); n != 1 {
						t.Errorf("Set-Cookie %d lần, muốn đúng lần xóa", n)
					}
					return
				}
				wantTokens(t, e, res, "AT-new", "RT-new")
			})
		}
	}
}

// TestTokenCommandCookieWriteFails kiểm cookie quá dài thành 500 không lộ token: phiên mới của
// lệnh không ghi được thì không đụng cookie, cặp lệnh trả về không ghi được thì vẫn giữ RT-new.
func TestTokenCommandCookieWriteFails(t *testing.T) {
	for _, tc := range tokenCommands {
		t.Run(tc.name+" phiên mới", func(t *testing.T) {
			e := newEnv(t)
			newRotatingIdentity(e, tc, nil, nil)
			long := randomToken(t, 20000)
			e.f.set("POST /auth/refresh", tokenPairHandler(long, "RT-new"))
			_ = e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, staleData())))

			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusBadRequest, "mfa_code_invalid")
			})
			res := e.do(t, "POST", tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusInternalServerError, "internal_error")
			wantNoSetCookie(t, res)
		})
		if !tc.newPair {
			continue
		}
		t.Run(tc.name+" cặp của lệnh", func(t *testing.T) {
			e := newEnv(t)
			newRotatingIdentity(e, tc, nil, nil)
			wantSession(t, e.do(t, "GET", "/api/session", "", withCookie(e.cookie(t, staleData()))), "signed_in")
			long := randomToken(t, 20000)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				writeCommandSuccess(w, tc, long, "RT-new")
			})
			res := e.do(t, "POST", tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusInternalServerError, "internal_error")
			wantTokens(t, e, res, "AT-new", "RT-new")
		})
	}
}
