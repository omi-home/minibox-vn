package api_test

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/uow"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// newPassword là mật khẩu mới dùng trong test đổi mật khẩu.
const newPassword = "mat-khau-moi-2026-x"

// loginMFA đăng nhập chủ shop, đăng ký và xác nhận MFA, trả cặp token có MFA:
// access là token mới có mfa, refresh giữ nguyên refresh token của phiên.
func (e *env) loginMFA(t *testing.T) (access, refresh string) {
	t.Helper()
	tok := e.login(t)
	access, refresh = tok["accessToken"].(string), tok["refreshToken"].(string)
	secret := decodeMfaSecret(t, e.enrollMFA(t, access)["secret"].(string))
	r := e.post(t, "/auth/mfa/confirm", map[string]string{"refreshToken": refresh, "code": goodMFACode(secret)})
	if r.status != http.StatusOK {
		t.Fatalf("confirm MFA: %d %s", r.status, r.body)
	}
	return r.json(t)["tokens"].(map[string]any)["accessToken"].(string), refresh
}

// scopeOwnerToScopedRoles thay phân công owner toàn hệ thống của chủ shop
// bằng technical giới hạn hai kho và production giới hạn hai farm, qua repo
// thật trong transaction. technical có quyền ở từng kho nên permissions
// toàn hệ thống phải vẫn rỗng nếu GetMe chỉ đọc khóa "*".
func (e *env) scopeOwnerToScopedRoles(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	var ownerID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM account WHERE email_normalized = $1`, ownerEmail).Scan(&ownerID); err != nil {
		t.Fatalf("đọc id chủ shop: %v", err)
	}
	now := time.Now()
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, ownerID, []domain.Assignment{
			{RoleCode: "technical", Warehouses: []string{"kho-hn", "kho-hcm"}},
			{RoleCode: "production", Farms: []string{"farm-01", "farm-02"}},
		}, now)
	}); err != nil {
		t.Fatalf("đổi phân công sang technical/production: %v", err)
	}
}

// passwordChangedRows đếm dòng audit password_changed trong DB.
func (e *env) passwordChangedRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatalf("đếm audit password_changed: %v", err)
	}
	return n
}

// meOf gọi GET /me bằng access token và trả body JSON.
func (e *env) meOf(t *testing.T, access string) map[string]any {
	t.Helper()
	r := e.do(t, http.MethodGet, "/me", "", access, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET /me: %d %s", r.status, r.body)
	}
	return r.json(t)
}

// wantBool đọc một trường boolean của body, báo lỗi nếu thiếu hoặc sai kiểu.
func wantBool(t *testing.T, body map[string]any, field string, want bool) {
	t.Helper()
	got, ok := body[field].(bool)
	if !ok {
		t.Fatalf("%s = %v, muốn boolean %v", field, body[field], want)
	}
	if got != want {
		t.Errorf("%s = %v, muốn %v", field, got, want)
	}
}

// wantStringSlice đọc một trường mảng chuỗi, báo lỗi nếu thiếu hoặc sai kiểu.
func wantStringSlice(t *testing.T, body map[string]any, field string) []string {
	t.Helper()
	raw, ok := body[field].([]any)
	if !ok {
		t.Fatalf("%s = %v, muốn mảng chuỗi", field, body[field])
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("%s chứa phần tử không phải chuỗi: %v", field, v)
		}
		out = append(out, s)
	}
	return out
}

// TestMePwdOnlyHasNoPermissions kiểm token chỉ pwd: mfaVerified false,
// permissions rỗng, và đăng ký MFA dở vẫn chưa tính là đã bật.
func TestMePwdOnlyHasNoPermissions(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access := tok["accessToken"].(string)

	body := e.meOf(t, access)
	wantBool(t, body, "mfaEnabled", false)
	wantBool(t, body, "mfaVerified", false)
	if got := wantStringSlice(t, body, "permissions"); len(got) != 0 {
		t.Errorf("permissions = %v, muốn rỗng", got)
	}
	// Owner được giao owner toàn hệ thống lúc tạo.
	roles, _ := body["roles"].([]any)
	if len(roles) != 1 {
		t.Fatalf("roles = %v, muốn 1 phân công owner", body["roles"])
	}
	role, _ := roles[0].(map[string]any)
	if role["code"] != "owner" || role["name"] != "Chủ shop" {
		t.Errorf("role đầu = %v, muốn owner/Chủ shop", role)
	}
	if got := wantStringSlice(t, map[string]any{"x": role["farms"]}, "x"); len(got) != 0 {
		t.Errorf("farms = %v, muốn rỗng (toàn hệ thống)", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": role["warehouses"]}, "x"); len(got) != 0 {
		t.Errorf("warehouses = %v, muốn rỗng (toàn hệ thống)", got)
	}

	// Đăng ký MFA dở (đã enroll, chưa confirm) vẫn chưa tính là đã bật.
	e.enrollMFA(t, access)
	body = e.meOf(t, access)
	wantBool(t, body, "mfaEnabled", false)
	wantBool(t, body, "mfaVerified", false)
	if got := wantStringSlice(t, body, "permissions"); len(got) != 0 {
		t.Errorf("permissions sau enroll dở = %v, muốn rỗng", got)
	}
}

// TestMeWithMFAHasPermissions kiểm token đủ MFA: permissions đúng tập quyền
// toàn hệ thống của owner và mfaEnabled/mfaVerified đều true.
func TestMeWithMFAHasPermissions(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	body := e.meOf(t, mfaAccess)
	wantBool(t, body, "mfaEnabled", true)
	wantBool(t, body, "mfaVerified", true)
	got := wantStringSlice(t, body, "permissions")
	want := []string{
		"identity.staff.read", "identity.staff.manage", "identity.assignment.manage",
		"identity.role.read", "identity.role.manage", "identity.audit.read",
	}
	sortedGot := slices.Clone(got)
	sort.Strings(sortedGot)
	sortedWant := slices.Clone(want)
	sort.Strings(sortedWant)
	if !slices.Equal(sortedGot, sortedWant) {
		t.Errorf("permissions = %v, muốn %v", got, want)
	}
	roles, _ := body["roles"].([]any)
	if len(roles) != 1 {
		t.Fatalf("roles = %v, muốn 1 phân công owner", body["roles"])
	}
}

// TestMeScopedRoles kiểm hai phân công giới hạn phạm vi: technical với hai
// kho, production với hai farm. So đầy đủ code, tên, farms và warehouses của
// cả hai; permissions phải rỗng dù technical có identity.staff.read và
// identity.audit.read ở từng kho. Trả thiếu vai trò, thiếu mã, đảo
// farms/warehouses hoặc gộp quyền mọi phạm vi đều làm ca này hỏng.
func TestMeScopedRoles(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.scopeOwnerToScopedRoles(t)

	// Đăng nhập lại để token mang quyền theo phân công mới.
	mfaAccess, _ := e.loginMFA(t)

	body := e.meOf(t, mfaAccess)
	wantBool(t, body, "mfaEnabled", true)
	wantBool(t, body, "mfaVerified", true)
	if got := wantStringSlice(t, body, "permissions"); len(got) != 0 {
		t.Errorf("permissions = %v, muốn rỗng (technical chỉ có quyền ở wh:kho-hn/wh:kho-hcm)", got)
	}
	roles, _ := body["roles"].([]any)
	if len(roles) != 2 {
		t.Fatalf("roles = %v, muốn 2 phân công technical/production", body["roles"])
	}
	byCode := map[string]map[string]any{}
	for _, raw := range roles {
		role, _ := raw.(map[string]any)
		code, _ := role["code"].(string)
		byCode[code] = role
	}
	tech := byCode["technical"]
	if tech == nil {
		t.Fatalf("thiếu vai trò technical trong roles = %v", roles)
	}
	if tech["name"] != "Kỹ thuật" {
		t.Errorf("technical.name = %v, muốn Kỹ thuật", tech["name"])
	}
	if got := wantStringSlice(t, map[string]any{"x": tech["farms"]}, "x"); len(got) != 0 {
		t.Errorf("technical.farms = %v, muốn rỗng", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": tech["warehouses"]}, "x"); !slices.Equal(got, []string{"kho-hn", "kho-hcm"}) {
		t.Errorf("technical.warehouses = %v, muốn [kho-hn kho-hcm]", got)
	}
	prod := byCode["production"]
	if prod == nil {
		t.Fatalf("thiếu vai trò production trong roles = %v", roles)
	}
	if prod["name"] != "Điều phối sản xuất" {
		t.Errorf("production.name = %v, muốn Điều phối sản xuất", prod["name"])
	}
	if got := wantStringSlice(t, map[string]any{"x": prod["farms"]}, "x"); !slices.Equal(got, []string{"farm-01", "farm-02"}) {
		t.Errorf("production.farms = %v, muốn [farm-01 farm-02]", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": prod["warehouses"]}, "x"); len(got) != 0 {
		t.Errorf("production.warehouses = %v, muốn rỗng", got)
	}
}

// TestChangePasswordRequiresMFA kiểm đổi mật khẩu bằng token chỉ pwd bị chặn
// 403 mfa_required và mật khẩu không đổi.
func TestChangePasswordRequiresMFA(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access, refresh := tok["accessToken"].(string), tok["refreshToken"].(string)

	r := e.do(t, http.MethodPost, "/me/password", "application/json", access,
		strings.NewReader(`{"refreshToken":"`+refresh+`","currentPassword":"`+ownerPassword+`","newPassword":"`+newPassword+`"}`))
	wantProblem(t, r, http.StatusForbidden, "mfa_required")

	// Mật khẩu cũ vẫn đăng nhập được và không có dòng password_changed.
	r = e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword})
	if r.status != http.StatusOK {
		t.Fatalf("đăng nhập bằng mật khẩu cũ sau khi bị chặn: %d %s", r.status, r.body)
	}
	if n := e.passwordChangedRows(t); n != 0 {
		t.Errorf("bị chặn 403 vẫn ghi %d dòng password_changed, muốn 0", n)
	}
}

// TestChangePasswordWrongCurrentIs400 kiểm đổi mật khẩu với mật khẩu hiện tại
// sai trả 400 current_password_invalid và mật khẩu không đổi.
func TestChangePasswordWrongCurrentIs400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, refresh := e.loginMFA(t)

	r := e.do(t, http.MethodPost, "/me/password", "application/json", mfaAccess,
		strings.NewReader(`{"refreshToken":"`+refresh+`","currentPassword":"sai-mat-khau-2026","newPassword":"`+newPassword+`"}`))
	wantProblem(t, r, http.StatusBadRequest, "current_password_invalid")

	// Mật khẩu cũ vẫn đăng nhập được.
	r = e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword})
	if r.status != http.StatusOK {
		t.Fatalf("đăng nhập bằng mật khẩu cũ sau khi sai hiện tại: %d %s", r.status, r.body)
	}
	logs := e.logs.String()
	for name, secretVal := range map[string]string{
		"mật khẩu cũ": ownerPassword, "mật khẩu mới": newPassword, "mật khẩu sai": "sai-mat-khau-2026",
	} {
		if strings.Contains(logs, secretVal) {
			t.Errorf("log chứa %s", name)
		}
	}
}

// TestChangePasswordSuccess kiểm đổi mật khẩu đúng trả 204, đăng nhập bằng
// mật khẩu mới được, mật khẩu cũ bị từ chối.
func TestChangePasswordSuccess(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, refresh := e.loginMFA(t)

	r := e.do(t, http.MethodPost, "/me/password", "application/json", mfaAccess,
		strings.NewReader(`{"refreshToken":"`+refresh+`","currentPassword":"`+ownerPassword+`","newPassword":"`+newPassword+`"}`))
	if r.status != http.StatusNoContent {
		t.Fatalf("đổi mật khẩu: %d %s", r.status, r.body)
	}
	if len(r.body) != 0 {
		t.Errorf("đổi mật khẩu body = %q, muốn rỗng", r.body)
	}

	// Mật khẩu mới đăng nhập được, mật khẩu cũ bị từ chối.
	r = e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": newPassword})
	if r.status != http.StatusOK {
		t.Fatalf("đăng nhập bằng mật khẩu mới: %d %s", r.status, r.body)
	}
	wantProblem(t, e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword}),
		http.StatusUnauthorized, "invalid_credentials")
}

// TestChangePasswordValidation kiểm đổi mật khẩu: mật khẩu mới yếu trả lỗi
// của CheckPassword, thiếu access token trả 401, và route không khai quyền
// thì bị chặn nên guard phải có ChangePassword.
func TestChangePasswordValidation(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, refresh := e.loginMFA(t)

	// Mật khẩu mới ngắn: lỗi của domain.CheckPassword.
	r := e.do(t, http.MethodPost, "/me/password", "application/json", mfaAccess,
		strings.NewReader(`{"refreshToken":"`+refresh+`","currentPassword":"`+ownerPassword+`","newPassword":"ngan"}`))
	wantProblem(t, r, http.StatusBadRequest, "password_too_short")

	// Thiếu access token: 401 unauthorized; mật khẩu cũ vẫn đăng nhập được
	// và không có dòng password_changed.
	r = e.do(t, http.MethodPost, "/me/password", "application/json", "",
		strings.NewReader(`{"refreshToken":"`+refresh+`","currentPassword":"`+ownerPassword+`","newPassword":"`+newPassword+`"}`))
	wantProblem(t, r, http.StatusUnauthorized, "unauthorized")

	r = e.post(t, "/auth/login", map[string]string{"identifier": ownerEmail, "password": ownerPassword})
	if r.status != http.StatusOK {
		t.Fatalf("đăng nhập bằng mật khẩu cũ sau 401: %d %s", r.status, r.body)
	}
	if n := e.passwordChangedRows(t); n != 0 {
		t.Errorf("bị chặn 401 vẫn ghi %d dòng password_changed, muốn 0", n)
	}
}
