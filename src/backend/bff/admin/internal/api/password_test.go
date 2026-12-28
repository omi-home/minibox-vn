package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"minibox/bff/admin/internal/clients/identity"
)

const (
	currentPassword = "mật khẩu hiện tại đủ dài"
	newPassword     = "mật khẩu mới đủ dài"
	wrongCurrent    = "mật khẩu sai hiện tại"
	shortNew        = "ngắn"
	pathPassword    = "/api/me/password"
	routePassword   = "POST /me/password"
)

// passwordCapture ghi lại request identity nhận được để test khẳng định BFF gửi đúng
// refresh token lấy từ phiên và đúng hai mật khẩu trình duyệt gửi.
type passwordCapture struct {
	auth, refresh, current, new string
}

// setPasswordHandler đặt route đổi mật khẩu của identity giả dùng chung bộ ghi bắt:
// mật khẩu hiện tại sai → 400 current_password_invalid, mật khẩu mới dưới ngưỡng thật
// của identity (10 rune, domain.CheckPassword) → 400 password_too_short.
func setPasswordHandler(e *testEnv, c *passwordCapture) {
	e.f.set(routePassword, func(w http.ResponseWriter, r *http.Request) {
		c.auth = r.Header.Get("Authorization")
		var body identity.ChangePasswordRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.refresh, c.current, c.new = body.RefreshToken, body.CurrentPassword, body.NewPassword
		switch {
		case body.CurrentPassword != currentPassword:
			problem(w, http.StatusBadRequest, "current_password_invalid")
		case utf8.RuneCountInString(body.NewPassword) < 10:
			problem(w, http.StatusBadRequest, "password_too_short")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}

func passwordBody(current, new string) string {
	b, _ := json.Marshal(map[string]string{"currentPassword": current, "newPassword": new})
	return string(b)
}

// TestPasswordSuccessKeepsCurrentSession kiểm thành công → 204 không body, cookie giữ nguyên
// và phiên hiện tại còn dùng được (GET /api/session vẫn signed_in).
func TestPasswordSuccessKeepsCurrentSession(t *testing.T) {
	e := newEnv(t)
	c := &passwordCapture{}
	setPasswordHandler(e, c)
	cookie := e.cookie(t, freshData())
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(cookie))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if body != "" {
		t.Errorf("body = %q, muốn trống", body)
	}
	wantNoSetCookie(t, res)
	if c.refresh != refreshTok || c.current != currentPassword || c.new != newPassword {
		t.Errorf("identity nhận refreshToken=%q currentPassword=%q newPassword=%q", c.refresh, c.current, c.new)
	}
	if c.auth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.auth)
	}
	// Phiên hiện tại còn dùng được sau khi đổi mật khẩu.
	res2 := e.do(t, "GET", "/api/session", "", withCookie(cookie))
	wantSession(t, res2, "signed_in")
}

// TestPasswordWrongCurrentKeepsCodeAndNoPasswordLeak kiểm mật khẩu hiện tại sai → 400 giữ mã,
// cookie giữ nguyên, body lỗi không lặp lại mật khẩu nào.
func TestPasswordWrongCurrentKeepsCodeAndNoPasswordLeak(t *testing.T) {
	e := newEnv(t)
	c := &passwordCapture{}
	setPasswordHandler(e, c)
	res := e.do(t, "POST", pathPassword, passwordBody(wrongCurrent, newPassword), withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if p["code"] != "current_password_invalid" || p["type"] != "urn:minibox:error:current_password_invalid" {
		t.Errorf("problem = %v, muốn current_password_invalid", p)
	}
	for _, secret := range []string{wrongCurrent, newPassword, refreshTok, accessTok} {
		if strings.Contains(body, secret) {
			t.Errorf("body lỗi chứa dữ liệu nhạy cảm %q", secret)
		}
	}
	wantNoSetCookie(t, res)
	if e.f.count(routePassword) != 1 {
		t.Errorf("gọi identity %d lần, muốn 1 (mật khẩu sai vẫn tới identity)", e.f.count(routePassword))
	}
}

// TestPasswordTooShortKeepsCodeAndNoPasswordLeak kiểm mật khẩu mới quá ngắn → 400 giữ mã password_too_short,
// body lỗi không lặp lại mật khẩu nào.
func TestPasswordTooShortKeepsCodeAndNoPasswordLeak(t *testing.T) {
	e := newEnv(t)
	c := &passwordCapture{}
	setPasswordHandler(e, c)
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, shortNew), withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if p["code"] != "password_too_short" || p["type"] != "urn:minibox:error:password_too_short" {
		t.Errorf("problem = %v, muốn password_too_short", p)
	}
	for _, secret := range []string{currentPassword, shortNew, refreshTok, accessTok} {
		if strings.Contains(body, secret) {
			t.Errorf("body lỗi chứa dữ liệu nhạy cảm %q", secret)
		}
	}
	wantNoSetCookie(t, res)
	if e.f.count(routePassword) != 1 {
		t.Errorf("gọi identity %d lần, muốn 1 (mật khẩu ngắn vẫn tới identity)", e.f.count(routePassword))
	}
}

// TestPasswordRequiresSession kiểm thiếu phiên → 401 session_expired và không gọi identity.
func TestPasswordRequiresSession(t *testing.T) {
	e := newEnv(t)
	setPasswordHandler(e, &passwordCapture{})
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), nil)
	wantProblem(t, res, http.StatusUnauthorized, "session_expired")
	wantNoSetCookie(t, res)
	if n := e.f.count(routePassword); n != 0 {
		t.Errorf("gọi identity %d lần khi thiếu phiên", n)
	}
}

// TestPasswordRejectsMissingOrigin kiểm thiếu Origin → 403 origin_rejected và không gọi identity.
func TestPasswordRejectsMissingOrigin(t *testing.T) {
	e := newEnv(t)
	setPasswordHandler(e, &passwordCapture{})
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), func(r *http.Request) {
		r.Header.Del("Origin")
		r.AddCookie(e.cookie(t, freshData()))
	})
	wantProblem(t, res, http.StatusForbidden, "origin_rejected")
	wantNoSetCookie(t, res)
	if n := e.f.count(routePassword); n != 0 {
		t.Errorf("gọi identity %d lần khi thiếu Origin", n)
	}
}

// TestPassword429KeepsRetryAfter kiểm đổi mật khẩu bị giới hạn lần thử thì giữ nguyên 429 và Retry-After.
func TestPassword429KeepsRetryAfter(t *testing.T) {
	e := newEnv(t)
	e.f.set(routePassword, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "61")
		problem(w, http.StatusTooManyRequests, "too_many_attempts")
	})
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusTooManyRequests, "too_many_attempts")
	if got := res.Header.Get("Retry-After"); got != "61" {
		t.Errorf("Retry-After = %q, muốn 61", got)
	}
	wantNoSetCookie(t, res)
}

// TestPasswordMFARequiredKeepsCookie kiểm phiên chưa qua MFA → 403 mfa_required giữ nguyên và giữ cookie.
func TestPasswordMFARequiredKeepsCookie(t *testing.T) {
	e := newEnv(t)
	e.f.set(routePassword, func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusForbidden, "mfa_required")
	})
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusForbidden, "mfa_required")
	wantNoSetCookie(t, res)
}

// TestPasswordIdentityDownIsUnavailable kiểm identity không liên lạc được → 503 service_unavailable,
// giữ cookie, không lộ mật khẩu.
func TestPasswordIdentityDownIsUnavailable(t *testing.T) {
	e := newEnv(t)
	setPasswordHandler(e, &passwordCapture{})
	e.f.srv.Close()
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if p["code"] != "service_unavailable" || p["type"] != "urn:minibox:error:service_unavailable" {
		t.Errorf("problem = %v, muốn service_unavailable", p)
	}
	for _, secret := range []string{currentPassword, newPassword} {
		if strings.Contains(body, secret) {
			t.Errorf("body lỗi chứa mật khẩu %q", secret)
		}
	}
	wantNoSetCookie(t, res)
}

// TestPasswordIdentity5xxBecomesUnavailable kiểm identity trả 5xx → 503 giữ cookie.
func TestPasswordIdentity5xxBecomesUnavailable(t *testing.T) {
	e := newEnv(t)
	e.f.set(routePassword, failing)
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	wantNoSetCookie(t, res)
}

// TestPasswordRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn: identity nhận refresh token đã làm mới.
func TestPasswordRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &passwordCapture{}
	setPasswordHandler(e, c)
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if c.refresh != "RT-new" {
		t.Errorf("identity nhận refresh token %q, muốn token đã làm mới RT-new", c.refresh)
	}
	if c.auth != "Bearer AT-new" {
		t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", c.auth)
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
	}
	// Cookie đã làm mới vẫn đứng sau khi đổi mật khẩu thành công; phiên dùng tiếp được.
	sc := sessionCookie(res)
	if sc == nil || sc.Value == "" {
		t.Fatalf("phiên sắp hết hạn phải ghi cookie đã làm mới: %+v", sc)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.AddCookie(sc)
	got, ok := e.codec.Read(req)
	if !ok || got.RefreshToken != "RT-new" {
		t.Errorf("cookie = %+v, ok = %v; muốn phiên đã làm mới", got, ok)
	}
}

// TestPasswordSessionExpiredClearsCookie kiểm identity trả 401 session_expired thì xóa cookie.
func TestPasswordSessionExpiredClearsCookie(t *testing.T) {
	e := newEnv(t)
	e.f.set(routePassword, func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusUnauthorized, "session_expired")
	})
	res := e.do(t, "POST", pathPassword, passwordBody(currentPassword, newPassword), withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusUnauthorized, "session_expired")
	wantCleared(t, res)
}

// TestPasswordLogsNoSecrets kiểm log BFF không chứa mật khẩu hay token dù thành công hay thất bại.
func TestPasswordLogsNoSecrets(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	setPasswordHandler(e, &passwordCapture{})
	cookie := withCookie(e.cookie(t, freshData()))
	for _, tc := range []struct{ current, new string }{
		{currentPassword, newPassword},
		{wrongCurrent, newPassword},
		{currentPassword, shortNew},
	} {
		res := e.do(t, "POST", pathPassword, passwordBody(tc.current, tc.new), cookie)
		_ = readBody(t, res)
	}
	out := logs.String()
	for _, secret := range []string{currentPassword, newPassword, wrongCurrent, shortNew, accessTok, refreshTok} {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa dữ liệu nhạy cảm %q: %s", secret, out)
		}
	}
}

// TestPasswordInvalidBody kiểm body thiếu trường, thừa trường, rỗng hoặc quá dài bị bộ kiểm hợp đồng
// chặn 400 invalid_request mà không gọi identity và không lặp lại mật khẩu được gửi.
func TestPasswordInvalidBody(t *testing.T) {
	long := strings.Repeat("x", 1025)
	cases := []struct {
		name, body string
	}{
		{"thiếu newPassword", fmt.Sprintf(`{"currentPassword":%q}`, currentPassword)},
		{"thiếu currentPassword", fmt.Sprintf(`{"newPassword":%q}`, newPassword)},
		{"trường lạ", fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q,"x":1}`, currentPassword, newPassword)},
		{"currentPassword rỗng", fmt.Sprintf(`{"currentPassword":"","newPassword":%q}`, newPassword)},
		{"newPassword rỗng", fmt.Sprintf(`{"currentPassword":%q,"newPassword":""}`, currentPassword)},
		{"currentPassword 1025 ký tự", fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, long, newPassword)},
		{"newPassword 1025 ký tự", fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, currentPassword, long)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setPasswordHandler(e, &passwordCapture{})
			res := e.do(t, "POST", pathPassword, tc.body, withCookie(e.cookie(t, freshData())))
			body := readBody(t, res)
			if res.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d; body %s", res.StatusCode, body)
			}
			var p map[string]any
			if err := json.Unmarshal([]byte(body), &p); err != nil {
				t.Fatalf("body %q: %v", body, err)
			}
			if p["code"] != "invalid_request" {
				t.Errorf("code = %v, muốn invalid_request", p["code"])
			}
			for _, secret := range []string{currentPassword, newPassword} {
				if strings.Contains(body, secret) {
					t.Errorf("body lỗi chứa mật khẩu %q", secret)
				}
			}
			wantNoSetCookie(t, res)
			if n := e.f.count(routePassword); n != 0 {
				t.Errorf("gọi identity %d lần khi body hỏng", n)
			}
		})
	}
}
