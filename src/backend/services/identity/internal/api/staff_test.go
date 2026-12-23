package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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

// auditCount đếm dòng audit_log theo action bằng kết nối riêng.
func (e *env) auditCount(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log WHERE action = $1`, action).Scan(&n); err != nil {
		t.Fatalf("đếm audit %s: %v", action, err)
	}
	return n
}

// scopedGrants đọc toàn bộ phân công của Ánh trực tiếp qua pool thành
// domain.Grant, để kiểm không đổi sau PUT bị chặn. Actor bị chặn cũng thiếu
// quyền đọc nhân viên nên không gọi GET /staff/{id} được trong hai test này.
func (e *env) scopedGrants(t *testing.T, scopedID uuid.UUID) []domain.Grant {
	t.Helper()
	ctx := context.Background()
	var grants []domain.Grant
	err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		var err error
		grants, err = store.NewAssignmentRepo().Grants(ctx, scopedID)
		return err
	})
	if err != nil {
		t.Fatalf("đọc phân công Ánh: %v", err)
	}
	return grants
}

// wantScopedGrants kiểm grants của Ánh giữ đúng hai phân công seed.
func wantScopedGrants(t *testing.T, grants []domain.Grant) {
	t.Helper()
	if len(grants) != 2 {
		t.Fatalf("grants = %+v, muốn 2 phân công", grants)
	}
	byRole := map[string]domain.Grant{}
	for _, g := range grants {
		byRole[g.RoleCode] = g
	}
	warehouse, ok := byRole["warehouse"]
	if !ok {
		t.Fatalf("thiếu warehouse trong %+v", grants)
	}
	if !slices.Equal(warehouse.Warehouses, []string{"kho-hn", "kho-hcm"}) || len(warehouse.Farms) != 0 {
		t.Errorf("warehouse = %+v, muốn warehouses [kho-hn kho-hcm], farms rỗng", warehouse.Assignment)
	}
	technical, ok := byRole["technical"]
	if !ok {
		t.Fatalf("thiếu technical trong %+v", grants)
	}
	if !slices.Equal(technical.Farms, []string{"farm-01"}) || len(technical.Warehouses) != 0 {
		t.Errorf("technical = %+v, muốn farms [farm-01], warehouses rỗng", technical.Assignment)
	}
}

// accountByEmailNorm đọc status và version của tài khoản theo email chuẩn
// hóa; n là số tài khoản khớp. Chỉ pgx.ErrNoRows mới trả n=0; lỗi DB khác
// làm test hỏng ngay.
func (e *env) accountByEmailNorm(t *testing.T, norm string) (status string, version int, n int) {
	t.Helper()
	err := e.pool.QueryRow(context.Background(),
		`SELECT status, version FROM account WHERE email_normalized = $1`, norm).Scan(&status, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, 0
	}
	if err != nil {
		t.Fatalf("đọc tài khoản %s: %v", norm, err)
	}
	return status, version, 1
}

// doJSON gọi một route ghi bằng body JSON và access token.
func (e *env) doJSON(t *testing.T, method, path, access string, body any) result {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return e.do(t, method, path, "application/json", access, bytes.NewReader(b))
}

// assignmentJSON dựng một phân công trong body ghi nhân viên.
func assignmentJSON(roleCode string, farms, warehouses []string) map[string]any {
	return map[string]any{"roleCode": roleCode, "farms": farms, "warehouses": warehouses}
}

// wantCreatedStaff kiểm body 201 của createStaff: id đúng UUID và
// activationToken không rỗng.
func wantCreatedStaff(t *testing.T, r result) (id string, activationToken string) {
	t.Helper()
	if r.status != http.StatusCreated {
		t.Fatalf("createStaff: %d %s", r.status, r.body)
	}
	body := r.json(t)
	id, _ = body["id"].(string)
	activationToken, _ = body["activationToken"].(string)
	if id == "" {
		t.Fatalf("createStaff thiếu id: %v", body)
	}
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("createStaff id = %q không phải UUID: %v", id, err)
	}
	if activationToken == "" {
		t.Fatalf("createStaff thiếu activationToken: %v", body)
	}
	return id, activationToken
}

// wantAssignments kiểm assignments của GET /staff/{id}: đúng số phần tử và
// đúng nội dung từng phần tử theo roleCode.
func wantAssignments(t *testing.T, item map[string]any, want []map[string]any) {
	t.Helper()
	got := staffAssignments(t, item)
	if len(got) != len(want) {
		t.Fatalf("assignments = %+v, muốn %d phần tử", got, len(want))
	}
	byRole := map[string]map[string]any{}
	for _, a := range got {
		code, _ := a["roleCode"].(string)
		byRole[code] = a
	}
	for _, w := range want {
		code := w["roleCode"].(string)
		a := byRole[code]
		if a == nil {
			t.Fatalf("thiếu phân công %s trong %+v", code, got)
		}
		if got := wantStringSlice(t, map[string]any{"x": a["farms"]}, "x"); !slices.Equal(got, w["farms"].([]string)) {
			t.Errorf("%s.farms = %v, muốn %v", code, got, w["farms"])
		}
		if got := wantStringSlice(t, map[string]any{"x": a["warehouses"]}, "x"); !slices.Equal(got, w["warehouses"].([]string)) {
			t.Errorf("%s.warehouses = %v, muốn %v", code, got, w["warehouses"])
		}
	}
}

// insertCustomRole thêm một vai trò tùy chỉnh với tập quyền toàn hệ thống
// cho trước qua SQL trực tiếp, chưa giao cho ai.
func (e *env) insertCustomRole(t *testing.T, code, name string, position int, perms []string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	roleID := uuid.NewV7()
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO role (id, code, name, description, limitation, position, version, created_at, updated_at)
		VALUES ($1, $2, $3, 'Vai trò dùng trong test phân công.', 'Chỉ dùng trong test.', $4, 1, $5, $5)`,
		roleID, code, name, position, now); err != nil {
		t.Fatalf("tạo vai trò %s: %v", code, err)
	}
	for _, p := range perms {
		if _, err := e.pool.Exec(ctx, `
			INSERT INTO role_permission (id, role_id, permission_code, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4)`, uuid.NewV7(), roleID, p, now); err != nil {
			t.Fatalf("cấp quyền %s cho %s: %v", p, code, err)
		}
	}
}

// grantCustomRole thêm một vai trò tùy chỉnh với tập quyền toàn hệ thống cho
// trước qua SQL trực tiếp, rồi giao vai trò đó cho chủ shop trong transaction.
func (e *env) grantCustomRole(t *testing.T, code, name string, position int, perms []string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	roleID := uuid.NewV7()
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO role (id, code, name, description, limitation, position, version, created_at, updated_at)
		VALUES ($1, $2, $3, 'Vai trò dùng trong test phân công.', 'Chỉ dùng trong test.', $4, 1, $5, $5)`,
		roleID, code, name, position, now); err != nil {
		t.Fatalf("tạo vai trò %s: %v", code, err)
	}
	for _, p := range perms {
		if _, err := e.pool.Exec(ctx, `
			INSERT INTO role_permission (id, role_id, permission_code, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4)`, uuid.NewV7(), roleID, p, now); err != nil {
			t.Fatalf("cấp quyền %s cho %s: %v", p, code, err)
		}
	}
	e.replaceOwnerAssignments(t, domain.Assignment{RoleCode: code})
}

// staleAuthToken làm già authenticated_at của phiên chủ shop xuống 6 phút
// trước, rồi refresh để nhận access token mới mang auth_time cũ: token vẫn
// hợp lệ (hạn 5 phút tính từ iat mới) nhưng không đạt step-up.
func (e *env) staleAuthToken(t *testing.T, refresh string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx,
		`UPDATE refresh_session SET authenticated_at = now() - interval '6 minutes' WHERE account_id = $1`,
		e.ownerID(t)); err != nil {
		t.Fatalf("làm già authenticated_at: %v", err)
	}
	r := e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh})
	if r.status != http.StatusOK {
		t.Fatalf("refresh sau khi làm già: %d %s", r.status, r.body)
	}
	return r.json(t)["accessToken"].(string)
}

// TestStaffWriteCreateAndChangeSucceeds kiểm đủ quyền và vừa xác thực:
// createStaff trả 201 kèm id và activationToken không rỗng, tài khoản mới
// pending với đủ hai phân công và một dòng staff_created không chứa token;
// changeAssignments nối tiếp trả 204, version tăng, phân công và nhật ký
// assignment_changed đổi đúng; log không chứa activationToken.
func TestStaffWriteCreateAndChangeSucceeds(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Đức Anh",
		"email":       "duc@minibox.vn",
		"assignments": []map[string]any{
			assignmentJSON("warehouse", []string{}, []string{"kho-hn", "kho-hcm"}),
			assignmentJSON("technical", []string{"farm-01"}, []string{}),
		},
	})
	id, activationToken := wantCreatedStaff(t, r)

	status, version, n := e.accountByEmailNorm(t, "duc@minibox.vn")
	if n != 1 || status != "pending" || version != 1 {
		t.Fatalf("tài khoản mới: status %q version %d n %d, muốn pending/1/1", status, version, n)
	}
	if got := e.auditCount(t, "staff_created"); got != 1 {
		t.Fatalf("staff_created = %d, muốn 1", got)
	}

	r = e.do(t, http.MethodGet, "/staff/"+id, "", mfaAccess, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET /staff/{id} sau tạo: %d %s", r.status, r.body)
	}
	item := r.json(t)
	if item["displayName"] != "Đức Anh" || item["status"] != "pending" {
		t.Fatalf("nhân viên mới = %+v, muốn Đức Anh/pending", item)
	}
	wantAssignments(t, item, []map[string]any{
		{"roleCode": "warehouse", "farms": []string{}, "warehouses": []string{"kho-hn", "kho-hcm"}},
		{"roleCode": "technical", "farms": []string{"farm-01"}, "warehouses": []string{}},
	})

	r = e.doJSON(t, http.MethodPut, "/staff/"+id+"/assignments", mfaAccess, map[string]any{
		"version":     1,
		"assignments": []map[string]any{assignmentJSON("warehouse", []string{}, []string{"kho-hcm"})},
	})
	if r.status != http.StatusNoContent {
		t.Fatalf("changeAssignments: %d %s", r.status, r.body)
	}
	if len(r.body) != 0 {
		t.Errorf("changeAssignments body = %q, muốn rỗng", r.body)
	}

	r = e.do(t, http.MethodGet, "/staff/"+id, "", mfaAccess, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET /staff/{id} sau đổi phân công: %d %s", r.status, r.body)
	}
	item = r.json(t)
	if item["version"] != float64(2) {
		t.Errorf("version sau đổi = %v, muốn 2", item["version"])
	}
	wantAssignments(t, item, []map[string]any{
		{"roleCode": "warehouse", "farms": []string{}, "warehouses": []string{"kho-hcm"}},
	})
	if got := e.auditCount(t, "assignment_changed"); got != 1 {
		t.Fatalf("assignment_changed = %d, muốn 1", got)
	}

	logs := e.logs.String()
	for name, secretVal := range map[string]string{
		"mật khẩu": ownerPassword, "link kích hoạt": activationToken, "access token": mfaAccess,
	} {
		if secretVal != "" && strings.Contains(logs, secretVal) {
			t.Errorf("log chứa %s", name)
		}
	}
}

// TestStaffWriteStaleAuthTimeIs401AndWritesNothing kiểm auth_time quá 5 phút
// (6 phút) bị chặn 401 step_up_required ở cả createStaff và
// changeAssignments, không ghi tài khoản hay nhật ký nào, trong khi cùng
// token đó vẫn đọc được GET /staff (route đọc không đòi step-up).
func TestStaffWriteStaleAuthTimeIs401AndWritesNothing(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	_, refresh := e.loginMFA(t)
	stale := e.staleAuthToken(t, refresh)

	// Token cũ vẫn hợp lệ cho route đọc thường.
	if r := e.do(t, http.MethodGet, "/staff", "", stale, nil); r.status != http.StatusOK {
		t.Fatalf("GET /staff bằng token cũ auth_time: %d %s", r.status, r.body)
	}

	r := e.doJSON(t, http.MethodPost, "/staff", stale, map[string]any{
		"displayName": "Người Bị Chặn",
		"email":       "bi-chan@minibox.vn",
		"assignments": []map[string]any{assignmentJSON("warehouse", []string{}, []string{"kho-hn"})},
	})
	wantProblem(t, r, http.StatusUnauthorized, "step_up_required")
	if _, _, n := e.accountByEmailNorm(t, "bi-chan@minibox.vn"); n != 0 {
		t.Errorf("tài khoản bị tạo dù thiếu step-up: %d", n)
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi thiếu step-up", got)
	}

	r = e.doJSON(t, http.MethodPut, "/staff/"+scopedID.String()+"/assignments", stale, map[string]any{
		"version":     7,
		"assignments": []map[string]any{assignmentJSON("sales", []string{}, []string{})},
	})
	wantProblem(t, r, http.StatusUnauthorized, "step_up_required")
	if got := e.auditCount(t, "assignment_changed"); got != 0 {
		t.Errorf("assignment_changed = %d, muốn 0 khi thiếu step-up", got)
	}
	r = e.do(t, http.MethodGet, "/staff/"+scopedID.String(), "", stale, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET nhân viên Ánh sau khi bị chặn: %d %s", r.status, r.body)
	}
	wantScopedStaff(t, r.json(t), scopedID)
}

// TestStaffWriteStaleVersionIs409 kiểm version cũ (6 thay vì 7) bị chặn 409
// conflict ở changeAssignments, kèm không đổi gì: version và phân công giữ
// nguyên, không dòng assignment_changed nào.
func TestStaffWriteStaleVersionIs409(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.doJSON(t, http.MethodPut, "/staff/"+scopedID.String()+"/assignments", mfaAccess, map[string]any{
		"version":     6,
		"assignments": []map[string]any{assignmentJSON("sales", []string{}, []string{})},
	})
	wantProblem(t, r, http.StatusConflict, "conflict")

	if got := e.auditCount(t, "assignment_changed"); got != 0 {
		t.Errorf("assignment_changed = %d, muốn 0 khi version cũ", got)
	}
	r = e.do(t, http.MethodGet, "/staff/"+scopedID.String(), "", mfaAccess, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET nhân viên Ánh sau 409: %d %s", r.status, r.body)
	}
	wantScopedStaff(t, r.json(t), scopedID)
}

// TestStaffWriteAssignmentsNeedAssignmentManage kiểm chỉ có
// identity.staff.manage mà gửi phân công khác rỗng thì createStaff bị chặn
// 403 forbidden và không tạo gì, còn gửi phân công rỗng thì thành công;
// changeAssignments cũng bị chặn 403 ở guard của route vì thiếu
// identity.assignment.manage, kèm không đổi version hay phân công.
func TestStaffWriteAssignmentsNeedAssignmentManage(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.grantCustomRole(t, "staff-manager", "Quản lý nhân viên", 10, []string{domain.PermStaffManage})
	scopedID := e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Đức Anh",
		"email":       "duc-bi-chan@minibox.vn",
		"assignments": []map[string]any{assignmentJSON("warehouse", []string{}, []string{"kho-hn"})},
	})
	wantProblem(t, r, http.StatusForbidden, "forbidden")
	if _, _, n := e.accountByEmailNorm(t, "duc-bi-chan@minibox.vn"); n != 0 {
		t.Errorf("tài khoản bị tạo dù thiếu assignment.manage: %d", n)
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi thiếu assignment.manage", got)
	}

	// Không gửi phân công: chỉ cần staff.manage nên tạo được.
	r = e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Đức Anh",
		"email":       "duc@minibox.vn",
		"assignments": []map[string]any{},
	})
	wantCreatedStaff(t, r)
	if got := e.auditCount(t, "staff_created"); got != 1 {
		t.Fatalf("staff_created = %d, muốn 1 (chỉ ca phân công rỗng)", got)
	}

	r = e.doJSON(t, http.MethodPut, "/staff/"+scopedID.String()+"/assignments", mfaAccess, map[string]any{
		"version":     7,
		"assignments": []map[string]any{assignmentJSON("sales", []string{}, []string{})},
	})
	wantProblem(t, r, http.StatusForbidden, "forbidden")
	if got := e.auditCount(t, "assignment_changed"); got != 0 {
		t.Errorf("assignment_changed = %d, muốn 0 khi thiếu assignment.manage", got)
	}
	// Bị chặn 403 ở guard: Ánh giữ nguyên version 7 và hai phân công cũ.
	// Actor thiếu cả staff.read nên đọc trạng thái qua pool/repo, không qua GET.
	var status string
	var version int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT status, version FROM account WHERE id = $1`, scopedID).Scan(&status, &version); err != nil {
		t.Fatalf("đọc lại Ánh sau PUT bị chặn: %v", err)
	}
	if status != "active" || version != 7 {
		t.Errorf("Ánh sau PUT bị chặn = %s/version %d, muốn active/7", status, version)
	}
	wantScopedGrants(t, e.scopedGrants(t, scopedID))
}

// TestStaffWriteScopedAssignmentManageIs403 kiểm người có
// identity.staff.manage toàn hệ thống nhưng identity.assignment.manage chỉ
// ở wh:kho-hn: POST kèm phân công và PUT đều trả 403 forbidden ở phạm vi
// toàn hệ thống, không tạo tài khoản, không đổi Ánh, không ghi nhật ký.
func TestStaffWriteScopedAssignmentManageIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	// Hai vai trò tùy chỉnh, mỗi vai trò giao đúng một lần cho chủ shop:
	// staff-create có mỗi staff.manage toàn hệ thống; assign-scoped có mỗi
	// assignment.manage nhưng chỉ giao theo kho-hn nên quyền nằm ở
	// wh:kho-hn, không ở "*".
	e.grantCustomRole(t, "staff-create", "Tạo nhân viên", 12, []string{domain.PermStaffManage})
	e.insertCustomRole(t, "assign-scoped", "Phân công theo kho", 13, []string{domain.PermAssignmentManage})
	e.replaceOwnerAssignments(t,
		domain.Assignment{RoleCode: "staff-create"},
		domain.Assignment{RoleCode: "assign-scoped", Warehouses: []string{"kho-hn"}},
	)
	scopedID := e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Đức Anh",
		"email":       "duc-scoped@minibox.vn",
		"assignments": []map[string]any{assignmentJSON("warehouse", []string{}, []string{"kho-hn"})},
	})
	wantProblem(t, r, http.StatusForbidden, "forbidden")
	if _, _, n := e.accountByEmailNorm(t, "duc-scoped@minibox.vn"); n != 0 {
		t.Errorf("tài khoản bị tạo dù assignment.manage chỉ ở kho-hn: %d", n)
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi assignment.manage chỉ ở kho-hn", got)
	}

	r = e.doJSON(t, http.MethodPut, "/staff/"+scopedID.String()+"/assignments", mfaAccess, map[string]any{
		"version":     7,
		"assignments": []map[string]any{assignmentJSON("sales", []string{}, []string{})},
	})
	wantProblem(t, r, http.StatusForbidden, "forbidden")
	if got := e.auditCount(t, "assignment_changed"); got != 0 {
		t.Errorf("assignment_changed = %d, muốn 0 khi assignment.manage chỉ ở kho-hn", got)
	}
	var status string
	var version int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT status, version FROM account WHERE id = $1`, scopedID).Scan(&status, &version); err != nil {
		t.Fatalf("đọc lại Ánh sau PUT bị chặn: %v", err)
	}
	if status != "active" || version != 7 {
		t.Errorf("Ánh sau PUT bị chặn = %s/version %d, muốn active/7", status, version)
	}
	wantScopedGrants(t, e.scopedGrants(t, scopedID))
}

// TestStaffWriteInvalidDisplayName kiểm tên rỗng và tên 101 ký tự đều bị
// domain trả 400 display_name_invalid (không phải invalid_request của hợp
// đồng), không tạo tài khoản và không ghi nhật ký.
func TestStaffWriteInvalidDisplayName(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	for _, tc := range []struct {
		name string
		disp string
	}{
		{"rỗng", ""},
		{"101 ký tự", strings.Repeat("Đ", 101)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			email := "ten-loi-" + tc.name + "@minibox.vn"
			if tc.name == "rỗng" {
				email = "ten-rong@minibox.vn"
			} else {
				email = "ten-dai@minibox.vn"
			}
			r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
				"displayName": tc.disp,
				"email":       email,
				"assignments": []map[string]any{},
			})
			wantProblem(t, r, http.StatusBadRequest, "display_name_invalid")
			if _, _, n := e.accountByEmailNorm(t, email); n != 0 {
				t.Errorf("tài khoản bị tạo dù tên %s không hợp lệ: %d", tc.name, n)
			}
		})
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi tên không hợp lệ", got)
	}
}

// TestStaffWriteCreateNeedsStaffManage kiểm thiếu identity.staff.manage
// bị chặn 403 forbidden ở createStaff kể cả khi không gửi phân công, và
// không tạo tài khoản hay nhật ký nào.
func TestStaffWriteCreateNeedsStaffManage(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.grantCustomRole(t, "assign-manager", "Quản lý phân công", 11, []string{domain.PermAssignmentManage})
	mfaAccess, _ := e.loginMFA(t)

	r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
		"displayName": "Người Không Quyền",
		"email":       "khong-quyen@minibox.vn",
		"assignments": []map[string]any{},
	})
	wantProblem(t, r, http.StatusForbidden, "forbidden")
	if _, _, n := e.accountByEmailNorm(t, "khong-quyen@minibox.vn"); n != 0 {
		t.Errorf("tài khoản bị tạo dù thiếu staff.manage: %d", n)
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi thiếu staff.manage", got)
	}
}
