package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"uuid"

	"minibox/services/identity/internal/domain"
)

// keyed gửi một thao tác ghi với đúng khóa chống trùng key; body nil là không gửi body.
func (e *env) keyed(t *testing.T, key uuid.UUID, method, path, access string, body any) result {
	t.Helper()
	var reader io.Reader
	contentType := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader, contentType = bytes.NewReader(b), "application/json"
	}
	return e.do(t, method, path, contentType, access, reader, func(r *http.Request) {
		r.Header.Set("Idempotency-Key", key.String())
	})
}

// wantAudits kiểm số dòng nhật ký của một action.
func (e *env) wantAudits(t *testing.T, action string, want int) {
	t.Helper()
	if got := e.auditCount(t, action); got != want {
		t.Errorf("%s = %d dòng, muốn %d", action, got, want)
	}
}

// wantKeyWithoutBody kiểm khóa đã lưu cho chủ shop với response_body null.
func (e *env) wantKeyWithoutBody(t *testing.T, key uuid.UUID) {
	t.Helper()
	var account uuid.UUID
	var isNull bool
	if err := e.pool.QueryRow(context.Background(),
		`SELECT account_id, response_body IS NULL FROM idempotency_key WHERE request_key = $1`, key).Scan(&account, &isNull); err != nil {
		t.Fatalf("đọc khóa: %v", err)
	}
	if account != e.ownerID(t) || !isNull {
		t.Errorf("khóa của %s, body null = %v; muốn của chủ shop và null", account, isNull)
	}
}

// wantDone kiểm response 204 không body, không Content-Type.
func wantDone(t *testing.T, name string, r result) {
	t.Helper()
	contentType := r.header.Get("Content-Type")
	if r.status != http.StatusNoContent || len(r.body) != 0 || contentType != "" {
		t.Fatalf("%s: %d %q %q, muốn 204 không body, không Content-Type", name, r.status, contentType, r.body)
	}
}

// newStaff là body tạo nhân viên "Đức Anh" với phân công giới hạn theo kho và trang trại.
func newStaff(email string) map[string]any {
	return map[string]any{
		"displayName": "Đức Anh",
		"email":       email,
		"assignments": []map[string]any{
			assignmentJSON("warehouse", []string{}, []string{"kho-hn", "kho-hcm"}),
			assignmentJSON("technical", []string{"farm-01"}, []string{}),
		},
	}
}

// TestIdempotencyCreateStaffWithheld kiểm tạo nhân viên hai lần cùng khóa chỉ
// tạo một lần, và lần hai không trả hay lưu link kích hoạt.
func TestIdempotencyCreateStaffWithheld(t *testing.T) {
	e := setup(t)
	e.activate(t)
	access, _ := e.loginMFA(t)
	key := uuid.New()

	id, token := wantCreatedStaff(t, e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn")))
	again := e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn"))
	wantProblem(t, again, http.StatusConflict, "idempotency_result_withheld")
	if strings.Contains(string(again.body), token) || strings.Contains(string(again.body), "activationToken") {
		t.Errorf("lần hai trả link: %s", again.body)
	}

	var ids []string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT array_agg(id::text) FROM account WHERE display_name = 'Đức Anh'`).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != id {
		t.Errorf("tài khoản Đức Anh = %v, muốn đúng [%s]", ids, id)
	}
	e.wantAudits(t, "staff_created", 1)
	e.wantKeyWithoutBody(t, key)
	if strings.Contains(e.logs.String(), token) {
		t.Error("log chứa link kích hoạt")
	}
}

// TestIdempotencyResetStaffWithheld kiểm cấp lại link hai lần cùng khóa chỉ
// cấp một lần, và link của lần đầu còn dùng được.
func TestIdempotencyResetStaffWithheld(t *testing.T) {
	e := setup(t)
	e.activate(t)
	duc, _ := e.seedActiveStaffWithSession(t)
	access, _ := e.loginMFA(t)
	key, path := uuid.New(), "/staff/"+duc.String()+"/activation-link"

	first := e.keyed(t, key, http.MethodPost, path, access, nil)
	if first.status != http.StatusOK {
		t.Fatalf("cấp lại link: %d %s", first.status, first.body)
	}
	token, _ := first.json(t)["activationToken"].(string)
	again := e.keyed(t, key, http.MethodPost, path, access, nil)
	wantProblem(t, again, http.StatusConflict, "idempotency_result_withheld")
	if strings.Contains(string(again.body), "activationToken") {
		t.Errorf("lần hai trả link: %s", again.body)
	}
	e.wantAudits(t, "link_issued", 1)
	e.wantKeyWithoutBody(t, key)

	wantDone(t, "kích hoạt bằng link lần đầu",
		e.post(t, "/auth/activate", map[string]string{"token": token, "password": newPassword}))
}

// TestIdempotencyReplaysWrites kiểm bốn thao tác không trả nội dung: gửi hai
// lần cùng khóa đều 204, dữ liệu và nhật ký chỉ đổi một lần.
func TestIdempotencyReplaysWrites(t *testing.T) {
	e := setup(t)
	e.activate(t)
	anh := e.seedScopedStaff(t)
	duc, _ := e.seedActiveStaffWithSession(t)
	access, _ := e.loginMFA(t)

	for _, op := range []struct {
		name, method, path string
		body               any
		action             string
	}{
		{"khóa", http.MethodPost, "/staff/" + duc.String() + "/lock", nil, "staff_locked"},
		{"mở khóa", http.MethodPost, "/staff/" + duc.String() + "/unlock", nil, "staff_unlocked"},
		{"đổi phân công", http.MethodPut, "/staff/" + anh.String() + "/assignments", map[string]any{
			"version": 7, "assignments": []map[string]any{assignmentJSON("warehouse", []string{}, []string{"kho-hcm"})},
		}, "assignment_changed"},
		{"sửa quyền", http.MethodPut, "/roles/warehouse/permissions", map[string]any{
			"version": 1, "permissions": []string{"identity.staff.read", "identity.audit.read"},
		}, "role_changed"},
	} {
		key := uuid.New()
		wantDone(t, op.name+" lần một", e.keyed(t, key, op.method, op.path, access, op.body))
		wantDone(t, op.name+" lần hai", e.keyed(t, key, op.method, op.path, access, op.body))
		e.wantAudits(t, op.action, 1)
		e.wantKeyWithoutBody(t, key)
	}

	if status, version := e.accountState(t, duc); status != "active" || version != 5 {
		t.Errorf("Đức = %s/version %d, muốn active/5", status, version)
	}
	item := e.do(t, http.MethodGet, "/staff/"+anh.String(), "", access, nil).json(t)
	if item["version"] != float64(8) {
		t.Errorf("version của Ánh = %v, muốn 8", item["version"])
	}
	wantAssignments(t, item, []map[string]any{
		{"roleCode": "warehouse", "farms": []string{}, "warehouses": []string{"kho-hcm"}},
	})
	role := e.getRole(t, access, "warehouse")
	wantRoleHeader(t, role, "warehouse", "Nhân viên kho", 2, 2)
	wantRolePerms(t, role, []string{"identity.staff.read", "identity.audit.read"})
}

// TestIdempotencyKeyReused kiểm khóa đã dùng mà gửi cho nhân viên khác, vai
// trò khác, nội dung khác hoặc thao tác khác đều bị 409, không đổi gì.
func TestIdempotencyKeyReused(t *testing.T) {
	e := setup(t)
	e.activate(t)
	anh := e.seedScopedStaff(t)
	duc, _ := e.seedActiveStaffWithSession(t)
	access, _ := e.loginMFA(t)

	lockKey, createKey, roleKey := uuid.New(), uuid.New(), uuid.New()
	wantDone(t, "khóa Đức", e.keyed(t, lockKey, http.MethodPost, "/staff/"+duc.String()+"/lock", access, nil))
	wantCreatedStaff(t, e.keyed(t, createKey, http.MethodPost, "/staff", access, newStaff("moi@minibox.vn")))
	wantDone(t, "sửa quyền sales", e.keyed(t, roleKey, http.MethodPut, "/roles/sales/permissions", access,
		map[string]any{"version": 1, "permissions": []string{"identity.staff.read"}}))
	audits := e.auditTotal(t)

	for _, c := range []struct {
		name         string
		key          uuid.UUID
		method, path string
		body         any
	}{
		{"nhân viên khác", lockKey, http.MethodPost, "/staff/" + anh.String() + "/lock", nil},
		{"thao tác khác, cùng nhân viên", lockKey, http.MethodPost, "/staff/" + duc.String() + "/unlock", nil},
		{"nội dung khác", createKey, http.MethodPost, "/staff", newStaff("khac@minibox.vn")},
		{"vai trò khác", roleKey, http.MethodPut, "/roles/warehouse/permissions",
			map[string]any{"version": 1, "permissions": []string{"identity.staff.read"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantProblem(t, e.keyed(t, c.key, c.method, c.path, access, c.body), http.StatusConflict, "idempotency_key_reused")
			if got := e.auditTotal(t); got != audits {
				t.Errorf("audit_log = %d dòng, muốn %d", got, audits)
			}
			e.wantScopedUnchanged(t, anh)
			if status, version := e.accountState(t, duc); status != "locked" || version != 4 {
				t.Errorf("Đức = %s/version %d, muốn locked/4", status, version)
			}
			if _, _, n := e.accountByEmailNorm(t, "khac@minibox.vn"); n != 0 {
				t.Error("tài khoản khac@minibox.vn bị tạo")
			}
			e.wantWarehouseUnchanged(t)
		})
	}
}

// TestIdempotencyFailedFirstRunsAgain kiểm lần đầu lỗi không giữ khóa: sửa
// nguyên nhân rồi gửi lại cùng khóa thì chạy như lần đầu.
func TestIdempotencyFailedFirstRunsAgain(t *testing.T) {
	e := setup(t)
	e.activate(t)
	duc, _ := e.seedActiveStaffWithSession(t)
	access, _ := e.loginMFA(t)
	key, ctx := uuid.New(), context.Background()

	wantProblem(t, e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn")), http.StatusConflict, "email_taken")
	var keys int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_key`).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != 0 {
		t.Errorf("idempotency_key = %d dòng sau khi lỗi, muốn 0", keys)
	}
	e.wantAudits(t, "staff_created", 0)

	if _, err := e.pool.Exec(ctx, `UPDATE account SET email = 'duc.cu@minibox.vn', email_normalized = 'duc.cu@minibox.vn' WHERE id = $1`, duc); err != nil {
		t.Fatal(err)
	}
	wantCreatedStaff(t, e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn")))
	e.wantAudits(t, "staff_created", 1)
}

// TestIdempotencyChecksAccessBeforeReplay kiểm người gọi mất quyền hoặc quá
// hạn step-up gửi lại khóa đã xong thì bị chặn như thường, không nhận kết quả cũ.
func TestIdempotencyChecksAccessBeforeReplay(t *testing.T) {
	for _, c := range []struct {
		name   string
		token  func(t *testing.T, e *env, refresh string) string
		status int
		code   string
	}{
		{"mất quyền", func(t *testing.T, e *env, refresh string) string {
			t.Helper()
			e.replaceOwnerAssignments(t, domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}})
			r := e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh})
			if r.status != http.StatusOK {
				t.Fatalf("refresh: %d %s", r.status, r.body)
			}
			return r.json(t)["accessToken"].(string)
		}, http.StatusForbidden, "forbidden"},
		{"quá hạn step-up", func(t *testing.T, e *env, refresh string) string {
			t.Helper()
			return e.staleAuthToken(t, refresh)
		}, http.StatusUnauthorized, "step_up_required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			e.activate(t)
			duc, _ := e.seedActiveStaffWithSession(t)
			access, refresh := e.loginMFA(t)
			lockKey, createKey, lockPath := uuid.New(), uuid.New(), "/staff/"+duc.String()+"/lock"
			wantDone(t, "khóa Đức", e.keyed(t, lockKey, http.MethodPost, lockPath, access, nil))
			wantCreatedStaff(t, e.keyed(t, createKey, http.MethodPost, "/staff", access, newStaff("moi@minibox.vn")))
			audits := e.auditTotal(t)

			access = c.token(t, e, refresh)
			wantProblem(t, e.keyed(t, lockKey, http.MethodPost, lockPath, access, nil), c.status, c.code)
			wantProblem(t, e.keyed(t, createKey, http.MethodPost, "/staff", access, newStaff("moi@minibox.vn")), c.status, c.code)
			if got := e.auditTotal(t); got != audits {
				t.Errorf("audit_log = %d dòng, muốn %d", got, audits)
			}
			if status, version := e.accountState(t, duc); status != "locked" || version != 4 {
				t.Errorf("Đức = %s/version %d, muốn locked/4", status, version)
			}
		})
	}
}

// TestIdempotencyCreateStaffNeedsAssignmentManageOnReplay kiểm người đã tạo
// nhân viên có phân công rồi mất identity.assignment.manage (còn
// identity.staff.manage) gửi lại cùng khóa thì bị 403, không ghi gì thêm.
func TestIdempotencyCreateStaffNeedsAssignmentManageOnReplay(t *testing.T) {
	e := setup(t)
	e.activate(t)
	access, refresh := e.loginMFA(t)
	key := uuid.New()
	wantCreatedStaff(t, e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn")))
	count := func() (n [3]int) {
		t.Helper()
		if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM account),
			(SELECT count(*) FROM audit_log), (SELECT count(*) FROM idempotency_key)`).Scan(&n[0], &n[1], &n[2]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()

	e.grantCustomRole(t, "staff-manager", "Quản lý nhân viên", 10, []string{domain.PermStaffManage})
	r := e.post(t, "/auth/refresh", map[string]string{"refreshToken": refresh})
	if r.status != http.StatusOK {
		t.Fatalf("refresh: %d %s", r.status, r.body)
	}
	access = r.json(t)["accessToken"].(string)
	wantProblem(t, e.keyed(t, key, http.MethodPost, "/staff", access, newStaff("duc@minibox.vn")), http.StatusForbidden, "forbidden")
	if after := count(); after != before {
		t.Errorf("số tài khoản, nhật ký, khóa = %v, muốn %v", after, before)
	}
}
