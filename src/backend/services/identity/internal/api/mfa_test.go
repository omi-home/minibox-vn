package api_test

import (
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"minibox/services/identity/internal/domain"
)

// enrollMFA gọi POST /auth/mfa/enroll bằng access token và trả body JSON.
func (e *env) enrollMFA(t *testing.T, access string) map[string]any {
	t.Helper()
	r := e.do(t, http.MethodPost, "/auth/mfa/enroll", "application/json", access, strings.NewReader(`{}`))
	if r.status != http.StatusOK {
		t.Fatalf("enroll: %d %s", r.status, r.body)
	}
	return r.json(t)
}

// decodeMfaSecret giải Base32 không đệm của secret enroll trả về.
func decodeMfaSecret(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		t.Fatalf("secret %q không phải Base32 không đệm: %v", s, err)
	}
	return b
}

// goodMFACode tính mã TOTP đúng của secret ở thời điểm hiện tại.
func goodMFACode(secret []byte) string {
	return domain.TOTPCode(secret, time.Now().Unix()/30)
}

// badMFACode trả mã 6 số chắc chắn không khớp secret ở thời điểm hiện tại.
func badMFACode(secret []byte) string {
	for _, c := range []string{"000000", "111111", "222222", "333333"} {
		if _, ok := domain.MatchTOTP(secret, c, time.Now(), nil); !ok {
			return c
		}
	}
	panic("ba bước không thể khớp cả bốn mã")
}

// accessTokenMethods giải payload của access token JWT (không kiểm chữ ký) và
// trả amr, để test chắc token đã mang MFA.
func accessTokenMethods(t *testing.T, token string) []string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("access token không phải JWT: %q", token)
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("payload không giải được: %v", err)
	}
	var claims struct {
		AMR []string `json:"amr"`
	}
	if err := json.Unmarshal(b, &claims); err != nil {
		t.Fatalf("payload không phải JSON: %v", err)
	}
	return claims.AMR
}

// TestMFAFullFlow đi trọn luồng: đăng nhập chỉ mật khẩu → enroll → confirm bằng
// mã đúng nhận 10 mã khôi phục và cặp token có MFA (amr chứa mfa) → gọi được
// route cần đăng nhập; mã sai trả 400 mfa_code_invalid; verify bằng mã khôi
// phục trả TokenPair và mã đó không dùng lại được lần hai; log không chứa
// secret, mã hay token.
func TestMFAFullFlow(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access, refresh := tok["accessToken"].(string), tok["refreshToken"].(string)

	// Route cần đăng nhập vẫn vào được bằng token preMFA (GET /me).
	if r := e.do(t, http.MethodGet, "/me", "", access, nil); r.status != http.StatusOK {
		t.Fatalf("me sau login: %d %s", r.status, r.body)
	}

	enroll := e.enrollMFA(t, access)
	secretStr, _ := enroll["secret"].(string)
	uri, _ := enroll["otpauthUri"].(string)
	if secretStr == "" || uri == "" {
		t.Fatalf("enroll thiếu secret/otpauthUri: %v", enroll)
	}
	secret := decodeMfaSecret(t, secretStr)
	if len(secret) != 20 {
		t.Fatalf("secret giải được %d byte, muốn 20", len(secret))
	}
	if got := domain.TOTPURI(secret, ownerEmail); got != uri {
		t.Fatalf("otpauthUri = %q, muốn %q", uri, got)
	}
	// Enroll lần hai trả cùng secret.
	if again := e.enrollMFA(t, access); again["secret"] != secretStr {
		t.Fatalf("enroll lần hai trả secret khác: %v", again)
	}

	// Confirm sai mã: 400 mfa_code_invalid.
	wrong := badMFACode(secret)
	wantProblem(t, e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": refresh, "code": wrong}),
		http.StatusBadRequest, "mfa_code_invalid")

	// Confirm đúng mã: 10 mã khôi phục khác nhau và TokenPair; refresh token giữ nguyên.
	good := goodMFACode(secret)
	r := e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": refresh, "code": good})
	if r.status != http.StatusOK {
		t.Fatalf("confirm: %d %s", r.status, r.body)
	}
	body := r.json(t)
	codes, _ := body["recoveryCodes"].([]any)
	if len(codes) != 10 {
		t.Fatalf("recoveryCodes = %v, muốn 10 mã", body["recoveryCodes"])
	}
	distinct := map[string]bool{}
	for _, c := range codes {
		distinct[c.(string)] = true
	}
	if len(distinct) != 10 {
		t.Fatalf("recoveryCodes có mã trùng: %v", codes)
	}
	tokens, _ := body["tokens"].(map[string]any)
	if tokens == nil || tokens["accessToken"] == "" || tokens["refreshToken"] != refresh {
		t.Fatalf("tokens = %v, muốn access token mới và refresh token giữ nguyên", tokens)
	}
	mfaAccess := tokens["accessToken"].(string)
	if methods := accessTokenMethods(t, mfaAccess); len(methods) != 2 || methods[0] != "pwd" || methods[1] != "mfa" {
		t.Fatalf("amr của access token sau confirm = %v, muốn [pwd mfa]", methods)
	}
	// Gọi được route cần đăng nhập bằng token có MFA.
	if r = e.do(t, http.MethodGet, "/me", "", mfaAccess, nil); r.status != http.StatusOK {
		t.Fatalf("me sau confirm: %d %s", r.status, r.body)
	}

	// Verify sai mã khôi phục: 400 mfa_code_invalid.
	wantProblem(t, e.post(t, "/auth/mfa/verify", map[string]string{"refreshToken": refresh, "code": "ABCD-EFGH"}),
		http.StatusBadRequest, "mfa_code_invalid")

	// Verify đúng mã khôi phục: 200 TokenPair, refresh token không đổi.
	r = e.post(t, "/auth/mfa/verify", map[string]string{"refreshToken": refresh, "code": codes[0].(string)})
	if r.status != http.StatusOK {
		t.Fatalf("verify: %d %s", r.status, r.body)
	}
	vt := r.json(t)
	if vt["accessToken"] == "" || vt["refreshToken"] != refresh {
		t.Fatalf("verify tokens = %v, muốn TokenPair giữ refresh token", vt)
	}
	if methods := accessTokenMethods(t, vt["accessToken"].(string)); len(methods) != 2 || methods[1] != "mfa" {
		t.Fatalf("amr sau verify = %v, muốn [pwd mfa]", methods)
	}

	// Mã khôi phục đã dùng không dùng lại được lần hai.
	wantProblem(t, e.post(t, "/auth/mfa/verify", map[string]string{"refreshToken": refresh, "code": codes[0].(string)}),
		http.StatusBadRequest, "mfa_code_invalid")

	// Log có ghi request nhưng không chứa secret, mã hay token.
	logs := e.logs.String()
	if !strings.Contains(logs, "/auth/mfa/confirm") {
		t.Fatalf("log không ghi request MFA: %q", logs)
	}
	for name, fragment := range map[string]string{
		"secret TOTP":          secretStr,
		"otpauthUri":           uri,
		"mã sai":               wrong,
		"mã đúng":              good,
		"access token đầu":     access,
		"access token có MFA":  mfaAccess,
		"access token verify":  vt["accessToken"].(string),
		"refresh token":        refresh,
		"mã khôi phục đầu":     codes[0].(string),
		"mã khôi phục thứ hai": codes[1].(string),
	} {
		if strings.Contains(logs, fragment) {
			t.Errorf("log chứa %s", name)
		}
	}
}

// TestMFACodeTooLongIsRejected kiểm code dài quá 32 ký tự bị hợp đồng chặn
// bằng 400 invalid_request ở cả confirm và verify.
func TestMFACodeTooLongIsRejected(t *testing.T) {
	e := setup(t)
	long := strings.Repeat("1", 33)
	wantProblem(t, e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": "la", "code": long}),
		http.StatusBadRequest, "invalid_request")
	wantProblem(t, e.post(t, "/auth/mfa/verify", map[string]string{"refreshToken": "la", "code": long}),
		http.StatusBadRequest, "invalid_request")
}

// TestMFATooManyAttemptsReturns429 kiểm quá ngưỡng lần thử trả 429
// too_many_attempts kèm Retry-After, kể cả khi gửi mã đúng.
func TestMFATooManyAttemptsReturns429(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access, refresh := tok["accessToken"].(string), tok["refreshToken"].(string)
	secret := decodeMfaSecret(t, e.enrollMFA(t, access)["secret"].(string))
	bad := badMFACode(secret)

	for range 5 {
		wantProblem(t, e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": refresh, "code": bad}),
			http.StatusBadRequest, "mfa_code_invalid")
	}
	r := e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": refresh, "code": goodMFACode(secret)})
	wantProblem(t, r, http.StatusTooManyRequests, "too_many_attempts")
	if got := r.header.Get("Retry-After"); got == "" {
		t.Errorf("429 thiếu header Retry-After")
	}
}

// TestMFAEnrollRequiresAccessToken kiểm enroll thiếu token hoặc token sai đều 401.
func TestMFAEnrollRequiresAccessToken(t *testing.T) {
	e := setup(t)
	wantProblem(t, e.do(t, http.MethodPost, "/auth/mfa/enroll", "application/json", "", strings.NewReader(`{}`)),
		http.StatusUnauthorized, "unauthorized")
	wantProblem(t, e.do(t, http.MethodPost, "/auth/mfa/enroll", "application/json", "khong.phai.jwt", strings.NewReader(`{}`)),
		http.StatusUnauthorized, "unauthorized")
}
