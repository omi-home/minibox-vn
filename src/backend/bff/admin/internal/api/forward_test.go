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
