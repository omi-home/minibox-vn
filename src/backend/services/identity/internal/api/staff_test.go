package api_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/uow"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// seedScopedStaff tạo một tài khoản staff khác (không phải chủ shop) với tên
// có dấu tiếng Việt, version 7 khác mặc định, và một phân công giới hạn theo
// kho qua repo thật trong transaction, rồi trả id của tài khoản đó.
func (e *env) seedScopedStaff(t *testing.T) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	id := uuid.NewV7()
	_, err := e.pool.Exec(ctx, `
		INSERT INTO account (id, kind, email, email_normalized, display_name, status, version, created_at, updated_at)
		VALUES ($1, 'staff', $2, $2, $3, 'active', 7, $4, $4)`,
		id, "anh@minibox.vn", "Ánh", now)
	if err != nil {
		t.Fatalf("tạo nhân viên Ánh: %v", err)
	}
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, id, []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
			{RoleCode: "technical", Farms: []string{"farm-01"}},
		}, now)
	}); err != nil {
		t.Fatalf("gán phân công giới hạn: %v", err)
	}
	return id
}

// replaceOwnerAssignments thay toàn bộ phân công của chủ shop bằng assignments
// cho trước qua repo thật trong transaction.
func (e *env) replaceOwnerAssignments(t *testing.T, assignments ...domain.Assignment) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	ownerID := e.ownerID(t)
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, ownerID, assignments, now)
	}); err != nil {
		t.Fatalf("thay phân công chủ shop: %v", err)
	}
}

// ownerID đọc id của chủ shop khởi tạo trong setup.
func (e *env) ownerID(t *testing.T) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(),
		`SELECT id FROM account WHERE email_normalized = $1`, ownerEmail).Scan(&id); err != nil {
		t.Fatalf("đọc id chủ shop: %v", err)
	}
	return id
}

// staffItems đọc trường items của body GET /staff.
func staffItems(t *testing.T, r result) []map[string]any {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("GET /staff: %d %s", r.status, r.body)
	}
	raw, _ := r.json(t)["items"].([]any)
	items := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		item, _ := v.(map[string]any)
		items = append(items, item)
	}
	return items
}

// staffAssignments đọc assignments của một mục nhân viên.
func staffAssignments(t *testing.T, item map[string]any) []map[string]any {
	t.Helper()
	raw, _ := item["assignments"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		assignment, _ := v.(map[string]any)
		out = append(out, assignment)
	}
	return out
}

// wantNoSecretLeak kiểm body gốc không chứa hash, token hay secret; "eyJ"
// là đầu của JWT nên so trên body gốc, không đổi chữ hoa thường.
func wantNoSecretLeak(t *testing.T, body string) {
	t.Helper()
	lowered := strings.ToLower(body)
	for _, needle := range []string{"hash", "token", "secret", "password"} {
		if strings.Contains(lowered, needle) {
			t.Errorf("response chứa %q: %s", needle, body)
		}
	}
	if strings.Contains(body, "eyJ") {
		t.Errorf("response chứa JWT (eyJ...): %s", body)
	}
}

// wantScopedStaff kiểm một mục nhân viên Ánh đầy đủ nội dung: trường cơ
// bản, version đúng 7, chưa từng đăng nhập sau MFA nên không có
// lastSignInAt, và hai phân công kèm roleName với phạm vi giới hạn.
func wantScopedStaff(t *testing.T, item map[string]any, scopedID uuid.UUID) {
	t.Helper()
	if item["displayName"] != "Ánh" || item["email"] != "anh@minibox.vn" ||
		item["status"] != "active" || item["id"] != scopedID.String() {
		t.Fatalf("nhân viên = %+v, muốn Ánh/anh@minibox.vn/active/%s", item, scopedID)
	}
	if item["version"] != float64(7) {
		t.Errorf("version = %v, muốn 7", item["version"])
	}
	if _, present := item["lastSignInAt"]; present {
		t.Errorf("Ánh.lastSignInAt = %v, muốn vắng mặt (chưa từng đăng nhập sau MFA)", item["lastSignInAt"])
	}
	if item["lastActiveOwner"] != false {
		t.Errorf("Ánh.lastActiveOwner = %v, muốn false", item["lastActiveOwner"])
	}
	if item["mfaEnabled"] != false {
		t.Errorf("Ánh.mfaEnabled = %v, muốn false", item["mfaEnabled"])
	}
	assignments := staffAssignments(t, item)
	if len(assignments) != 2 {
		t.Fatalf("Ánh.assignments = %+v, muốn 2 phân công", assignments)
	}
	byRole := map[string]map[string]any{}
	for _, a := range assignments {
		code, _ := a["roleCode"].(string)
		byRole[code] = a
	}
	warehouse := byRole["warehouse"]
	if warehouse == nil {
		t.Fatalf("thiếu phân công warehouse: %+v", assignments)
	}
	if warehouse["roleName"] != "Nhân viên kho" {
		t.Errorf("warehouse.roleName = %v, muốn Nhân viên kho", warehouse["roleName"])
	}
	if got := wantStringSlice(t, map[string]any{"x": warehouse["warehouses"]}, "x"); !slices.Equal(got, []string{"kho-hn", "kho-hcm"}) {
		t.Errorf("warehouse.warehouses = %v, muốn [kho-hn kho-hcm]", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": warehouse["farms"]}, "x"); len(got) != 0 {
		t.Errorf("warehouse.farms = %v, muốn rỗng", got)
	}
	technical := byRole["technical"]
	if technical == nil {
		t.Fatalf("thiếu phân công technical: %+v", assignments)
	}
	if technical["roleName"] != "Kỹ thuật" {
		t.Errorf("technical.roleName = %v, muốn Kỹ thuật", technical["roleName"])
	}
	if got := wantStringSlice(t, map[string]any{"x": technical["farms"]}, "x"); !slices.Equal(got, []string{"farm-01"}) {
		t.Errorf("technical.farms = %v, muốn [farm-01]", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": technical["warehouses"]}, "x"); len(got) != 0 {
		t.Errorf("technical.warehouses = %v, muốn rỗng", got)
	}
}

// TestStaffReadWithPermissionReturns200 kiểm đủ quyền identity.staff.read
// ở phạm vi toàn hệ thống: list chứa chủ shop và nhân viên Ánh theo thứ tự
// tên tiếng Việt với đủ trường và phân công; get trả đúng một nhân viên kèm
// phân công giới hạn hai kho / một farm; response không có hash hay token;
// log không chứa mật khẩu, link kích hoạt hay access token.
func TestStaffReadWithPermissionReturns200(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	ownerID := e.ownerID(t)
	mfaAccess, _ := e.loginMFA(t)

	// List: thứ tự theo tên tiếng Việt: Ánh trước Chủ shop.
	r := e.do(t, http.MethodGet, "/staff", "", mfaAccess, nil)
	items := staffItems(t, r)
	if len(items) != 2 {
		t.Fatalf("items = %+v, muốn 2 nhân viên (Ánh, Chủ shop)", items)
	}
	wantScopedStaff(t, items[0], scopedID)
	if items[1]["displayName"] != "Chủ shop" || items[1]["id"] != ownerID.String() {
		t.Fatalf("items[1] = %+v, muốn Chủ shop/%s", items[1], ownerID)
	}
	ownerItem := items[1]
	// Chủ shop là chủ shop đang hoạt động duy nhất.
	if ownerItem["lastActiveOwner"] != true {
		t.Errorf("Chủ shop.lastActiveOwner = %v, muốn true (chủ shop duy nhất)", ownerItem["lastActiveOwner"])
	}
	// Chủ shop đã xác nhận MFA nên mfaEnabled true và có lastSignInAt.
	if ownerItem["mfaEnabled"] != true {
		t.Errorf("Chủ shop.mfaEnabled = %v, muốn true", ownerItem["mfaEnabled"])
	}
	if _, present := ownerItem["lastSignInAt"]; !present {
		t.Errorf("Chủ shop thiếu lastSignInAt: %+v", ownerItem)
	} else {
		parsed, err := time.Parse(time.RFC3339, ownerItem["lastSignInAt"].(string))
		if err != nil {
			t.Errorf("Chủ shop.lastSignInAt = %v không phải RFC3339: %v", ownerItem["lastSignInAt"], err)
		} else if time.Since(parsed) > time.Hour {
			t.Errorf("Chủ shop.lastSignInAt = %v quá cũ", parsed)
		}
	}
	wantNoSecretLeak(t, string(r.body))

	// Get: đúng nhân viên Ánh kèm phân công giới hạn, không có hash/token.
	r = e.do(t, http.MethodGet, "/staff/"+scopedID.String(), "", mfaAccess, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET /staff/{id}: %d %s", r.status, r.body)
	}
	wantScopedStaff(t, r.json(t), scopedID)
	wantNoSecretLeak(t, string(r.body))

	logs := e.logs.String()
	for name, secretVal := range map[string]string{
		"mật khẩu": ownerPassword, "link kích hoạt": e.activationTok, "access token": mfaAccess,
	} {
		if secretVal != "" && strings.Contains(logs, secretVal) {
			t.Errorf("log chứa %s", name)
		}
	}
}

// TestStaffReadMissingPermissionIs403 kiểm thiếu quyền identity.staff.read
// ở phạm vi toàn hệ thống bị chặn 403 forbidden ở cả list và get, dù đã qua
// MFA kiểm ở guard. Bỏ khai quyền trong routes làm ca này hỏng.
func TestStaffReadMissingPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	// Owner đổi sang production giới hạn theo farm: qua MFA nhưng không có
	// identity.staff.read ở phạm vi toàn hệ thống nào cả.
	e.replaceOwnerAssignments(t, domain.Assignment{RoleCode: "production", Farms: []string{"farm-01", "farm-02"}})
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/staff", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	wantProblem(t, e.do(t, http.MethodGet, "/staff/"+scopedID.String(), "", mfaAccess, nil), http.StatusForbidden, "forbidden")
}

// TestStaffReadScopedPermissionIs403 kiểm quyền chỉ có trong phạm vi
// wh:kho-hn (technical giới hạn hai kho) vẫn bị chặn 403 forbidden cho cả
// list và get, vì route đòi quyền ở phạm vi toàn hệ thống. Bỏ truyền scope
// Global vào authz.Ensure làm ca này hỏng.
func TestStaffReadScopedPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	// Owner đổi sang technical giới hạn hai kho: có identity.staff.read ở
	// wh:kho-hn và wh:kho-hcm nhưng không ở "*".
	e.scopeOwnerToScopedRoles(t)
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/staff", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	wantProblem(t, e.do(t, http.MethodGet, "/staff/"+scopedID.String(), "", mfaAccess, nil), http.StatusForbidden, "forbidden")
}

// TestStaffReadUnknownIDIs404 kiểm id lạ trả 404 not_found.
func TestStaffReadUnknownIDIs404(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	unknown := uuid.NewV7().String()
	wantProblem(t, e.do(t, http.MethodGet, "/staff/"+unknown, "", mfaAccess, nil), http.StatusNotFound, "not_found")
}

// TestStaffReadWithoutMFAIs403 kiểm token chỉ pwd (chưa qua MFA) bị chặn
// 403 mfa_required ở cả list và get trước khi xét quyền.
func TestStaffReadWithoutMFAIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access := tok["accessToken"].(string)

	wantProblem(t, e.do(t, http.MethodGet, "/staff", "", access, nil), http.StatusForbidden, "mfa_required")
	wantProblem(t, e.do(t, http.MethodGet, "/staff/"+e.ownerID(t).String(), "", access, nil), http.StatusForbidden, "mfa_required")
}

// TestStaffReadInvalidIDIs400 kiểm id không phải UUID bị chặn ở bước đọc
// tham số đường dẫn của mã sinh, và ErrorHandlerFunc đổi lỗi đó thành
// problem response 400 invalid_request trước khi tới handler.
func TestStaffReadInvalidIDIs400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/staff/abc", "", mfaAccess, nil), http.StatusBadRequest, "invalid_request")
}
