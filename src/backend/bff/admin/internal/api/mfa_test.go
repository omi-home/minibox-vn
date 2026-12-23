package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"minibox/bff/admin/internal/clients/identity"
)

const (
	mfaCode         = "123456"
	mfaWrongCode    = "999999"
	mfaAccessToken  = "AT-mfa"
	mfaRefreshToken = "RT-mfa"
	enrollSecret    = "JBSWY3DPEHPK3PXP"
	enrollURI       = "otpauth://totp/Minibox:anh%40minibox.vn?secret=" + enrollSecret + "&issuer=Minibox"
)

// recoveryCodes là mười mã khôi phục identity giả trả về; test so cả nội dung, không chỉ số lượng.
var recoveryCodes = []string{
	"AB32-CD45", "EF67-GH89", "JK23-LM45", "NP67-QR89", "ST23-UV45",
	"WX67-YZ89", "AB34-CD56", "EF78-GH9A", "JK34-LM56", "NP78-QR9A",
}

// mfaCapture ghi lại request identity nhận được để test khẳng định BFF gửi đúng
// refresh token lấy từ phiên và đúng code của trình duyệt.
type mfaCapture struct {
	enrollAuth                  string
	confirmRefresh, confirmCode string
	verifyRefresh, verifyCode   string
}

// setMFAHandlers đặt ba route MFA của identity giả dùng chung bộ ghi bắt.
func setMFAHandlers(e *testEnv, c *mfaCapture) {
	e.f.set("POST /auth/mfa/enroll", func(w http.ResponseWriter, r *http.Request) {
		c.enrollAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"secret":%q,"otpauthUri":%q}`, enrollSecret, enrollURI)
	})
	e.f.set("POST /auth/mfa/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body identity.ConfirmMFARequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.confirmRefresh, c.confirmCode = body.RefreshToken, body.Code
		if body.Code != mfaCode {
			problem(w, http.StatusBadRequest, "mfa_code_invalid")
			return
		}
		codes, _ := json.Marshal(recoveryCodes)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"recoveryCodes":%s,"tokens":{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q}}`,
			codes, mfaAccessToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
			mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
	})
	e.f.set("POST /auth/mfa/verify", func(w http.ResponseWriter, r *http.Request) {
		var body identity.VerifyMFARequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.verifyRefresh, c.verifyCode = body.RefreshToken, body.Code
		if body.Code != mfaCode {
			problem(w, http.StatusBadRequest, "mfa_code_invalid")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q}`,
			mfaAccessToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
			mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
	})
}

// assertNoTokens kiểm body và mọi header (trừ chính Set-Cookie) không chứa token nào.
func assertNoTokens(t *testing.T, res *http.Response, body string) {
	t.Helper()
	for _, tok := range []string{accessTok, refreshTok, mfaAccessToken, mfaRefreshToken} {
		if strings.Contains(body, tok) {
			t.Errorf("body chứa token")
		}
		for name, vals := range res.Header {
			if name == "Set-Cookie" {
				continue
			}
			for _, v := range vals {
				if strings.Contains(v, tok) {
					t.Errorf("header %s chứa token", name)
				}
			}
		}
	}
}

// assertMFACookie kiểm cookie trong res là phiên đã qua MFA (AT-mfa/RT-mfa).
func assertMFACookie(t *testing.T, e *testEnv, res *http.Response) {
	t.Helper()
	if n := len(res.Header.Values("Set-Cookie")); n != 1 {
		t.Fatalf("Set-Cookie xuất hiện %d lần, muốn 1", n)
	}
	c := sessionCookie(res)
	if c == nil || c.Value == "" {
		t.Fatalf("cookie phiên mới trống: %+v", c)
	}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(c)
	got, ok := e.codec.Read(req)
	if !ok || got.AccessToken != mfaAccessToken || got.RefreshToken != mfaRefreshToken {
		t.Fatalf("cookie = %+v, ok = %v; muốn phiên đã qua MFA", got, ok)
	}
}

func TestMFAEnrollForwards(t *testing.T) {
	e := newEnv(t)
	c := &mfaCapture{}
	setMFAHandlers(e, c)
	res := e.do(t, "POST", "/api/auth/mfa/enroll", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var out struct {
		Secret     string `json:"secret"`
		OtpauthUri string `json:"otpauthUri"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Secret != enrollSecret || out.OtpauthUri != enrollURI {
		t.Errorf("enroll = %+v", out)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.enrollAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.enrollAuth)
	}
}

func TestMFAConfirmSetsNewCookie(t *testing.T) {
	e := newEnv(t)
	c := &mfaCapture{}
	setMFAHandlers(e, c)
	res := e.do(t, "POST", "/api/auth/mfa/confirm", `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.RecoveryCodes, recoveryCodes) {
		t.Errorf("recoveryCodes = %v, muốn %v", out.RecoveryCodes, recoveryCodes)
	}
	assertNoTokens(t, res, body)
	assertMFACookie(t, e, res)
	if c.confirmRefresh != refreshTok || c.confirmCode != mfaCode {
		t.Errorf("identity nhận refreshToken=%q code=%q, muốn refresh token của phiên và mã trình duyệt gửi", c.confirmRefresh, c.confirmCode)
	}
}

func TestMFAVerifySetsNewCookie(t *testing.T) {
	e := newEnv(t)
	c := &mfaCapture{}
	setMFAHandlers(e, c)
	res := e.do(t, "POST", "/api/auth/mfa/verify", `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	assertNoTokens(t, res, body)
	assertMFACookie(t, e, res)
	if c.verifyRefresh != refreshTok || c.verifyCode != mfaCode {
		t.Errorf("identity nhận refreshToken=%q code=%q, muốn refresh token của phiên và mã trình duyệt gửi", c.verifyRefresh, c.verifyCode)
	}
}

// TestMFAWrongCodeKeepsCookie kiểm mã sai: 400 mfa_code_invalid được giữ nguyên và cookie không đổi.
func TestMFAWrongCodeKeepsCookie(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"confirm", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			c := &mfaCapture{}
			setMFAHandlers(e, c)
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaWrongCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "mfa_code_invalid")
			wantNoSetCookie(t, res)
			if e.f.count(tc.route) != 1 {
				t.Errorf("gọi identity %d lần, muốn 1 (mã sai vẫn tới identity)", e.f.count(tc.route))
			}
			got := c.confirmCode + c.verifyCode
			if got != mfaWrongCode {
				t.Errorf("identity nhận code %q, muốn mã trình duyệt gửi", got)
			}
		})
	}
}

// TestMFAEnrollErrorKeepsCookie kiểm enroll bị identity từ chối thì giữ nguyên mã lỗi và cookie.
func TestMFAEnrollErrorKeepsCookie(t *testing.T) {
	e := newEnv(t)
	e.f.set("POST /auth/mfa/enroll", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusConflict, "mfa_already_enabled")
	})
	res := e.do(t, "POST", "/api/auth/mfa/enroll", "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusConflict, "mfa_already_enabled")
	wantNoSetCookie(t, res)
}

func TestMFARequiresSession(t *testing.T) {
	cases := []struct {
		name, path, body, route string
	}{
		{"enroll", "/api/auth/mfa/enroll", "", "POST /auth/mfa/enroll"},
		{"confirm", "/api/auth/mfa/confirm", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setMFAHandlers(e, &mfaCapture{})
			res := e.do(t, "POST", tc.path, tc.body, nil)
			wantProblem(t, res, http.StatusUnauthorized, "session_expired")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu phiên", n)
			}
		})
	}
}

func TestMFARejectsMissingOrigin(t *testing.T) {
	cases := []struct {
		name, path, body, route string
	}{
		{"enroll", "/api/auth/mfa/enroll", "", "POST /auth/mfa/enroll"},
		{"confirm", "/api/auth/mfa/confirm", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", `{"code":"` + mfaCode + `"}`, "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setMFAHandlers(e, &mfaCapture{})
			res := e.do(t, "POST", tc.path, tc.body, func(r *http.Request) {
				r.Header.Del("Origin")
				r.AddCookie(e.cookie(t, freshData()))
			})
			wantProblem(t, res, http.StatusForbidden, "origin_rejected")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu Origin", n)
			}
		})
	}
}

// TestMFA429KeepsRetryAfter kiểm confirm/verify bị giới hạn lần thử thì giữ nguyên 429 và Retry-After.
func TestMFA429KeepsRetryAfter(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"confirm", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "61")
				problem(w, http.StatusTooManyRequests, "too_many_attempts")
			})
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusTooManyRequests, "too_many_attempts")
			if got := res.Header.Get("Retry-After"); got != "61" {
				t.Errorf("Retry-After = %q, muốn 61", got)
			}
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFAIdentityDownIsUnavailable kiểm confirm/verify khi identity lỗi liên lạc thì 503 và giữ cookie.
func TestMFAIdentityDownIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"confirm", "/api/auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.srv.Close()
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFACookieTooLargeIs500 kiểm cặp token identity trả về quá dài làm ghi cookie lỗi thành 500 không lộ token hay mã khôi phục.
func TestMFACookieTooLargeIs500(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"confirm", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			longToken := randomToken(t, 20000)
			codes, _ := json.Marshal(recoveryCodes)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.route == "POST /auth/mfa/confirm" {
					fmt.Fprintf(w, `{"recoveryCodes":%s,"tokens":{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q}}`,
						codes, longToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
						mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
					return
				}
				fmt.Fprintf(w, `{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q}`,
					longToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
					mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339))
			})
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			if res.StatusCode != http.StatusInternalServerError {
				t.Fatalf("status = %d, muốn 500", res.StatusCode)
			}
			var p map[string]any
			body := readBody(t, res)
			if err := json.Unmarshal([]byte(body), &p); err != nil {
				t.Fatalf("body %q: %v", body, err)
			}
			if p["code"] != "internal_error" || p["type"] != "urn:minibox:error:internal_error" {
				t.Errorf("problem = %v, muốn internal_error", p)
			}
			if strings.Contains(body, longToken) {
				t.Error("body chứa token quá dài")
			}
			for _, rc := range recoveryCodes {
				if strings.Contains(body, rc) {
					t.Errorf("body chứa mã khôi phục %q khi ghi cookie lỗi", rc)
				}
			}
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFALogsNoSecrets kiểm log BFF không chứa mã, secret TOTP hay token dù thành công hay thất bại.
func TestMFALogsNoSecrets(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	setMFAHandlers(e, &mfaCapture{})
	cookie := withCookie(e.cookie(t, freshData()))
	for _, tc := range []struct{ path, body string }{
		{"/api/auth/mfa/enroll", ""},
		{"/api/auth/mfa/confirm", `{"code":"` + mfaCode + `"}`},
		{"/api/auth/mfa/verify", `{"code":"` + mfaCode + `"}`},
		{"/api/auth/mfa/confirm", `{"code":"` + mfaWrongCode + `"}`},
	} {
		res := e.do(t, "POST", tc.path, tc.body, cookie)
		_ = readBody(t, res)
	}
	out := logs.String()
	for _, secret := range append([]string{mfaCode, mfaWrongCode, enrollSecret, enrollURI, mfaAccessToken, mfaRefreshToken, accessTok, refreshTok}, recoveryCodes...) {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa dữ liệu nhạy cảm %q: %s", secret, out)
		}
	}
}

// TestMFABigIdentityBodyIsUnavailable kiểm body thành công vượt giới hạn đọc bị cắt nên decode lỗi thành 503 không đụng cookie.
func TestMFABigIdentityBodyIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"confirm", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				// JSON hợp lệ về hình dạng nhưng padding dài làm body vượt giới hạn đọc.
				pad := strings.Repeat("x", (64<<10)+1024)
				w.Header().Set("Content-Type", "application/json")
				if tc.route == "POST /auth/mfa/confirm" {
					fmt.Fprintf(w, `{"recoveryCodes":[%q],"tokens":{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q},"pad":"%s"}`,
						recoveryCodes[0], mfaAccessToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
						mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339), pad)
					return
				}
				fmt.Fprintf(w, `{"accessToken":%q,"accessTokenExpiresAt":%q,"refreshToken":%q,"sessionExpiresAt":%q,"pad":"%s"}`,
					mfaAccessToken, time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339),
					mfaRefreshToken, time.Now().Add(8*time.Hour).UTC().Format(time.RFC3339), pad)
			})
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFASessionExpiredClearsCookie kiểm identity trả 401 session_expired thì xóa cookie,
// kể cả khi phiên vừa được làm mới (stale).
func TestMFASessionExpiredClearsCookie(t *testing.T) {
	cases := []struct {
		name, path, route string
		stale             bool
	}{
		{"confirm tươi", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm", false},
		{"verify tươi", "/api/auth/mfa/verify", "POST /auth/mfa/verify", false},
		{"confirm sắp hết hạn", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm", true},
		{"verify sắp hết hạn", "/api/auth/mfa/verify", "POST /auth/mfa/verify", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusUnauthorized, "session_expired")
			})
			d := freshData()
			if tc.stale {
				d = staleData()
			}
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, d)))
			wantProblem(t, res, http.StatusUnauthorized, "session_expired")
			wantCleared(t, res)
			if n := len(res.Header.Values("Set-Cookie")); n != 1 {
				t.Errorf("Set-Cookie %d lần, muốn đúng lần xóa", n)
			}
		})
	}
}

// TestMFAIdentityErrorsBecomeUnavailable kiểm 5xx và lỗi không phải problem đều thành 503 giữ cookie.
func TestMFAIdentityErrorsBecomeUnavailable(t *testing.T) {
	cases := []struct {
		name, path, route string
		handler           func(http.ResponseWriter, *http.Request)
	}{
		{"confirm 5xx", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm", failing},
		{"verify 5xx", "/api/auth/mfa/verify", "POST /auth/mfa/verify", failing},
		{"confirm 4xx không problem", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("không phải problem"))
		}},
		{"verify 4xx không problem", "/api/auth/mfa/verify", "POST /auth/mfa/verify", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("không phải problem"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, tc.handler)
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFABadSuccessJSONIsUnavailable kiểm identity trả 200 với JSON hỏng thì 503 giữ cookie.
func TestMFABadSuccessJSONIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"confirm", "/api/auth/mfa/confirm", "POST /auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify", "POST /auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("không phải json"))
			})
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestMFARefreshedSessionUsesNewToken kiểm phiên sắp hết hạn: identity nhận refresh token đã làm mới.
func TestMFARefreshedSessionUsesNewToken(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"confirm", "/api/auth/mfa/confirm"},
		{"verify", "/api/auth/mfa/verify"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			c := &mfaCapture{}
			setMFAHandlers(e, c)
			res := e.do(t, "POST", tc.path, `{"code":"`+mfaCode+`"}`, withCookie(e.cookie(t, staleData())))
			body := readBody(t, res)
			if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
				t.Fatalf("status = %d; body %s", res.StatusCode, body)
			}
			got := c.confirmRefresh
			if tc.path == "/api/auth/mfa/verify" {
				got = c.verifyRefresh
			}
			if got != "RT-new" {
				t.Errorf("identity nhận refresh token %q, muốn token đã làm mới RT-new", got)
			}
			if e.f.count("POST /auth/refresh") != 1 {
				t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
			}
		})
	}
}
