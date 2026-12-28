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

// wantScopedUnchanged kiểm Ánh không đổi sau một PUT bị chặn: status và
// version qua pool (actor bị chặn cũng thiếu quyền đọc nhân viên nên không
// gọi GET /staff/{id} được trong hai test này), và hai phân công seed giữ
// nguyên qua repo thật.
func (e *env) wantScopedUnchanged(t *testing.T, scopedID uuid.UUID) {
	t.Helper()
	status, version := e.accountState(t, scopedID)
	if status != "active" || version != 7 {
		t.Errorf("Ánh sau PUT bị chặn = %s/version %d, muốn active/7", status, version)
	}
	ctx := context.Background()
	var grants []domain.Grant
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		var err error
		grants, err = store.NewAssignmentRepo().Grants(ctx, scopedID)
		return err
	}); err != nil {
		t.Fatalf("đọc phân công Ánh: %v", err)
	}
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
	e.insertCustomRole(t, code, name, position, perms)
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
	e.wantScopedUnchanged(t, scopedID)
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
	e.wantScopedUnchanged(t, scopedID)
}

// TestStaffWriteInvalidDisplayName kiểm tên rỗng và tên 101 ký tự đều bị
// domain trả 400 display_name_invalid (không phải invalid_request của hợp
// đồng), không tạo tài khoản và không ghi nhật ký.
func TestStaffWriteInvalidDisplayName(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	for _, tc := range []struct {
		name  string
		disp  string
		email string
	}{
		{"rỗng", "", "ten-rong@minibox.vn"},
		{"101 ký tự", strings.Repeat("Đ", 101), "ten-dai@minibox.vn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := e.doJSON(t, http.MethodPost, "/staff", mfaAccess, map[string]any{
				"displayName": tc.disp,
				"email":       tc.email,
				"assignments": []map[string]any{},
			})
			wantProblem(t, r, http.StatusBadRequest, "display_name_invalid")
			if _, _, n := e.accountByEmailNorm(t, tc.email); n != 0 {
				t.Errorf("tài khoản bị tạo dù tên %s không hợp lệ: %d", tc.name, n)
			}
		})
	}
	if got := e.auditCount(t, "staff_created"); got != 0 {
		t.Errorf("staff_created = %d, muốn 0 khi tên không hợp lệ", got)
	}
}

// seedActiveStaffWithSession tạo một nhân viên active tên "Đức" có mật khẩu
// dạng băm, một phân công giới hạn theo kho, và một phiên đăng nhập còn sống
// qua repo thật, rồi trả id và refresh token dạng gốc (chỉ giữ trong test,
// không ghi log). Phiên dùng qua refresh thật nên còn hạn 8 giờ từ lúc tạo.
func (e *env) seedActiveStaffWithSession(t *testing.T) (uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	id := uuid.NewV7()
	hash, err := store.NewArgon2Hasher().Hash(ctx, "mat-khau-duc-2026-x")
	if err != nil {
		t.Fatalf("băm mật khẩu Đức: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO account (id, kind, email, email_normalized, display_name, password_hash, status, version, created_at, updated_at)
		VALUES ($1, 'staff', $2, $2, $3, $4, 'active', 3, $5, $5)`,
		id, "duc@minibox.vn", "Đức", hash, now); err != nil {
		t.Fatalf("tạo nhân viên Đức: %v", err)
	}
	plain, tokenHash := domain.NewSecret()
	session := domain.NewSession(uuid.NewV7(), id, now)
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		if err := store.NewSessionRepo(e.pool).Add(ctx, session, tokenHash); err != nil {
			return err
		}
		return store.NewAssignmentRepo().Replace(ctx, id, []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
			{RoleCode: "technical", Farms: []string{"farm-01"}},
		}, now)
	}); err != nil {
		t.Fatalf("tạo phiên và phân công Đức: %v", err)
	}
	return id, plain
}

// sessionRevoked cho biết mọi phiên của tài khoản đều đã bị thu hồi.
func (e *env) sessionRevoked(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM refresh_session WHERE account_id = $1 AND revoked_at IS NULL`, id).Scan(&n); err != nil {
		t.Fatalf("đếm phiên còn sống của %s: %v", id, err)
	}
	return n == 0
}

// accountState đọc status và version của tài khoản theo id.
func (e *env) accountState(t *testing.T, id uuid.UUID) (string, int) {
	t.Helper()
	var status string
	var version int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT status, version FROM account WHERE id = $1`, id).Scan(&status, &version); err != nil {
		t.Fatalf("đọc trạng thái tài khoản %s: %v", id, err)
	}
	return status, version
}

// seedSession tạo một phiên còn sống mới cho tài khoản đã có qua repo thật
// và trả refresh token dạng gốc (chỉ giữ trong test, không ghi log).
func (e *env) seedSession(t *testing.T, accountID uuid.UUID) string {
	t.Helper()
	plain, tokenHash := domain.NewSecret()
	session := domain.NewSession(uuid.NewV7(), accountID, time.Now().UTC())
	if err := uow.New(e.pool).Do(context.Background(), func(ctx context.Context) error {
		return store.NewSessionRepo(e.pool).Add(ctx, session, tokenHash)
	}); err != nil {
		t.Fatalf("tạo phiên mới: %v", err)
	}
	return plain
}

// TestStaffStateLockUnlockAndResetSucceeds kiểm khóa/mở khóa/cấp lại link
// thành công: khóa trả 204 và refresh token của nhân viên bị khóa trả 401,
// nhật ký staff_locked đúng; mở khóa trả 204 và nhật ký staff_unlocked;
// cấp lại link trả 200 kèm activationToken không rỗng, tài khoản về pending,
// refresh token của phiên tạo sau mở khóa trả 401 vì phiên bị thu hồi khi
// cấp lại link, nhật ký link_issued; log không chứa token mới.
func TestStaffStateLockUnlockAndResetSucceeds(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID, refresh := e.seedActiveStaffWithSession(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/lock", "", mfaAccess, nil)
	if r.status != http.StatusNoContent {
		t.Fatalf("lockStaff: %d %s", r.status, r.body)
	}
	if len(r.body) != 0 {
		t.Errorf("lockStaff body = %q, muốn rỗng", r.body)
	}
	if status, _ := e.accountState(t, scopedID); status != "locked" {
		t.Errorf("trạng thái sau khóa = %q, muốn locked", status)
	}
	// Refresh token của người vừa bị khóa phải bị thu hồi: phiên bị đánh dấu
	// đã thu hồi (refresh tự chặn qua trạng thái tài khoản nên chỉ cột này
	// phân biệt được việc thu hồi thật).
	if !e.sessionRevoked(t, scopedID) {
		t.Errorf("phiên của Đức chưa bị thu hồi sau khi khóa")
	}
	wantProblem(t, e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh}), http.StatusUnauthorized, "session_expired")
	if got := e.auditCount(t, "staff_locked"); got != 1 {
		t.Fatalf("staff_locked = %d, muốn 1", got)
	}

	r = e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/unlock", "", mfaAccess, nil)
	if r.status != http.StatusNoContent {
		t.Fatalf("unlockStaff: %d %s", r.status, r.body)
	}
	if status, _ := e.accountState(t, scopedID); status != "active" {
		t.Errorf("trạng thái sau mở khóa = %q, muốn active", status)
	}
	if got := e.auditCount(t, "staff_unlocked"); got != 1 {
		t.Fatalf("staff_unlocked = %d, muốn 1", got)
	}

	// Phiên mới sau mở khóa: cấp lại link phải thu hồi phiên này, không chỉ
	// phiên cũ đã bị thu hồi lúc khóa.
	afterUnlockRefresh := e.seedSession(t, scopedID)

	r = e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/activation-link", "", mfaAccess, nil)
	if r.status != http.StatusOK {
		t.Fatalf("resetStaff: %d %s", r.status, r.body)
	}
	token, _ := r.json(t)["activationToken"].(string)
	if token == "" {
		t.Fatalf("resetStaff thiếu activationToken: %s", r.body)
	}
	if status, _ := e.accountState(t, scopedID); status != "pending" {
		t.Errorf("trạng thái sau cấp lại link = %q, muốn pending", status)
	}
	if !e.sessionRevoked(t, scopedID) {
		t.Errorf("phiên của Đức chưa bị thu hồi sau khi cấp lại link")
	}
	// Refresh token của phiên tạo sau mở khóa cũng phải trả 401 vì phiên bị
	// thu hồi khi cấp lại link (refresh tự chặn qua trạng thái pending
	// không phân biệt được RevokeAll, cột revoked_at ở trên mới phân biệt).
	wantProblem(t, e.post(t, "/auth/refresh", map[string]string{"refreshToken": afterUnlockRefresh}), http.StatusUnauthorized, "session_expired")
	if got := e.auditCount(t, "link_issued"); got != 1 {
		t.Fatalf("link_issued = %d, muốn 1", got)
	}
	if strings.Contains(e.logs.String(), token) {
		t.Errorf("log chứa activationToken vừa cấp")
	}
}

// TestStaffStateLastOwnerIs409 kiểm chủ shop đang hoạt động cuối cùng bị
// từ chối khóa và cấp lại link bằng 409 last_owner, trạng thái không đổi,
// không nhật ký mới.
func TestStaffStateLastOwnerIs409(t *testing.T) {
	e := setup(t)
	e.activate(t)
	ownerID := e.ownerID(t)
	mfaAccess, _ := e.loginMFA(t)
	_, beforeVersion := e.accountState(t, ownerID)

	wantProblem(t, e.do(t, http.MethodPost, "/staff/"+ownerID.String()+"/lock", "", mfaAccess, nil), http.StatusConflict, "last_owner")
	wantProblem(t, e.do(t, http.MethodPost, "/staff/"+ownerID.String()+"/activation-link", "", mfaAccess, nil), http.StatusConflict, "last_owner")

	status, version := e.accountState(t, ownerID)
	if status != "active" || version != beforeVersion {
		t.Errorf("chủ shop sau hai lần bị chặn = %s/version %d, muốn active/%d", status, version, beforeVersion)
	}
	if got := e.auditCount(t, "staff_locked"); got != 0 {
		t.Errorf("staff_locked = %d, muốn 0", got)
	}
	if got := e.auditCount(t, "link_issued"); got != 0 {
		t.Errorf("link_issued = %d, muốn 0", got)
	}
}

// TestStaffStateStaleAuthTimeIs401AndWritesNothing kiểm thiếu step-up
// (auth_time 6 phút) bị chặn 401 step_up_required ở cả ba thao tác, trạng
// thái và nhật ký không đổi, trong khi phiên của nhân viên mục tiêu vẫn
// dùng được (refresh thành công).
func TestStaffStateStaleAuthTimeIs401AndWritesNothing(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID, refresh := e.seedActiveStaffWithSession(t)
	_, ownerRefresh := e.loginMFA(t)
	stale := e.staleAuthToken(t, ownerRefresh)

	for _, suffix := range []string{"/lock", "/unlock", "/activation-link"} {
		wantProblem(t, e.do(t, http.MethodPost, "/staff/"+scopedID.String()+suffix, "", stale, nil), http.StatusUnauthorized, "step_up_required")
	}
	if status, _ := e.accountState(t, scopedID); status != "active" {
		t.Errorf("trạng thái sau khi thiếu step-up = %q, muốn active", status)
	}
	for _, action := range []string{"staff_locked", "staff_unlocked", "link_issued"} {
		if got := e.auditCount(t, action); got != 0 {
			t.Errorf("%s = %d, muốn 0", action, got)
		}
	}
	// Phiên mục tiêu không bị thu hồi: refresh vẫn thành công.
	if r := e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh}); r.status != http.StatusOK {
		t.Errorf("refresh của nhân viên mục tiêu sau khi bị chặn: %d %s", r.status, r.body)
	}
}

// seedCustomer tạo một tài khoản khách để kiểm id không phải nhân viên.
func (e *env) seedCustomer(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	now := time.Now().UTC()
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO account (id, kind, email, email_normalized, display_name, status, version, created_at, updated_at)
		VALUES ($1, 'customer', $2, $2, $3, 'active', 1, $4, $4)`,
		id, "khach@minibox.vn", "Khách", now); err != nil {
		t.Fatalf("tạo khách: %v", err)
	}
	return id
}

// TestStaffStateUnknownAndCustomerIDIs404 kiểm id lạ và id khách đều trả
// 404 not_found ở cả ba thao tác, không nhật ký nào.
func TestStaffStateUnknownAndCustomerIDIs404(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)
	unknown := uuid.NewV7()
	customer := e.seedCustomer(t)

	for _, id := range []uuid.UUID{unknown, customer} {
		for _, suffix := range []string{"/lock", "/unlock", "/activation-link"} {
			wantProblem(t, e.do(t, http.MethodPost, "/staff/"+id.String()+suffix, "", mfaAccess, nil), http.StatusNotFound, "not_found")
		}
	}
	for _, action := range []string{"staff_locked", "staff_unlocked", "link_issued"} {
		if got := e.auditCount(t, action); got != 0 {
			t.Errorf("%s = %d, muốn 0", action, got)
		}
	}
	if status, _ := e.accountState(t, customer); status != "active" {
		t.Errorf("khách sau ba lần gọi = %q, muốn active", status)
	}
}

// TestStaffStateInvalidStateIs409 kiểm khóa lần hai và mở khóa tài khoản
// không locked đều trả 409 account_state_invalid, không nhật ký thêm.
func TestStaffStateInvalidStateIs409(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID, _ := e.seedActiveStaffWithSession(t)
	mfaAccess, _ := e.loginMFA(t)

	if r := e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/lock", "", mfaAccess, nil); r.status != http.StatusNoContent {
		t.Fatalf("khóa lần đầu: %d %s", r.status, r.body)
	}
	wantProblem(t, e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/lock", "", mfaAccess, nil), http.StatusConflict, "account_state_invalid")
	if got := e.auditCount(t, "staff_locked"); got != 1 {
		t.Errorf("staff_locked = %d, muốn 1", got)
	}

	if r := e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/unlock", "", mfaAccess, nil); r.status != http.StatusNoContent {
		t.Fatalf("mở khóa: %d %s", r.status, r.body)
	}
	wantProblem(t, e.do(t, http.MethodPost, "/staff/"+scopedID.String()+"/unlock", "", mfaAccess, nil), http.StatusConflict, "account_state_invalid")
	if got := e.auditCount(t, "staff_unlocked"); got != 1 {
		t.Errorf("staff_unlocked = %d, muốn 1", got)
	}
}

// TestStaffStateMissingPermissionIs403 kiểm thiếu identity.staff.manage bị
// chặn 403 forbidden ở cả ba thao tác, trạng thái và nhật ký không đổi.
func TestStaffStateMissingPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.grantCustomRole(t, "no-staff-manage", "Không quản lý nhân viên", 14, []string{domain.PermStaffRead})
	scopedID, _ := e.seedActiveStaffWithSession(t)
	mfaAccess, _ := e.loginMFA(t)

	for _, suffix := range []string{"/lock", "/unlock", "/activation-link"} {
		wantProblem(t, e.do(t, http.MethodPost, "/staff/"+scopedID.String()+suffix, "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	}
	if status, _ := e.accountState(t, scopedID); status != "active" {
		t.Errorf("trạng thái sau khi thiếu quyền = %q, muốn active", status)
	}
	for _, action := range []string{"staff_locked", "staff_unlocked", "link_issued"} {
		if got := e.auditCount(t, action); got != 0 {
			t.Errorf("%s = %d, muốn 0", action, got)
		}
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

// badIdempotencyKeys là hai cách gửi sai Idempotency-Key: thiếu và không phải UUID.
var badIdempotencyKeys = map[string]func(*http.Request){
	"thiếu khóa": func(r *http.Request) { r.Header.Del("Idempotency-Key") },
	"khóa abc":   func(r *http.Request) { r.Header.Set("Idempotency-Key", "abc") },
}

// auditTotal đếm mọi dòng audit_log.
func (e *env) auditTotal(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatalf("đếm audit: %v", err)
	}
	return n
}

// TestStaffWriteIdempotencyKeyRequired kiểm năm thao tác ghi nhân viên thiếu
// hoặc sai Idempotency-Key đều bị 400 invalid_request, không đổi dữ liệu,
// không ghi nhật ký. Mỗi request đều hợp lệ nếu có khóa.
func TestStaffWriteIdempotencyKeyRequired(t *testing.T) {
	e := setup(t)
	e.activate(t)
	anh := e.seedScopedStaff(t)
	duc, _ := e.seedActiveStaffWithSession(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE account SET status = 'locked' WHERE id = $1`, duc); err != nil {
		t.Fatalf("khóa Đức: %v", err)
	}
	mfaAccess, _ := e.loginMFA(t)

	for _, op := range []struct{ name, method, path, body string }{
		{"createStaff", http.MethodPost, "/staff", `{"displayName":"Đức Anh","email":"moi@minibox.vn","assignments":[]}`},
		{"changeAssignments", http.MethodPut, "/staff/" + anh.String() + "/assignments", `{"version":7,"assignments":[]}`},
		{"lockStaff", http.MethodPost, "/staff/" + anh.String() + "/lock", ""},
		{"unlockStaff", http.MethodPost, "/staff/" + duc.String() + "/unlock", ""},
		{"resetStaff", http.MethodPost, "/staff/" + anh.String() + "/activation-link", ""},
	} {
		for name, edit := range badIdempotencyKeys {
			t.Run(op.name+"/"+name, func(t *testing.T) {
				contentType := ""
				if op.body != "" {
					contentType = "application/json"
				}
				audits := e.auditTotal(t)
				r := e.do(t, op.method, op.path, contentType, mfaAccess, strings.NewReader(op.body), edit)
				wantProblem(t, r, http.StatusBadRequest, "invalid_request")
				if got := e.auditTotal(t); got != audits {
					t.Errorf("audit_log = %d dòng, muốn %d", got, audits)
				}
				e.wantScopedUnchanged(t, anh)
				if status, version := e.accountState(t, duc); status != "locked" || version != 3 {
					t.Errorf("Đức = %s/version %d, muốn locked/3", status, version)
				}
				if _, _, n := e.accountByEmailNorm(t, "moi@minibox.vn"); n != 0 {
					t.Errorf("tài khoản bị tạo dù khóa sai: %d", n)
				}
			})
		}
	}
}
