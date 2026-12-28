package command_test

import (
	"context"
	"slices"
	"testing"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
)

// roleEnv bọc assignEnv (có hai chủ shop active, RoleRepo thật và auditor thật),
// thêm use case ChangeRole để kiểm sửa quyền của vai trò.
type roleEnv struct {
	*assignEnv
	changeRole *command.ChangeRole
}

// newRoleEnv tạo environment cho test ChangeRole: reuse newAssignEnv để có DB
// đã migrate, hai chủ shop active, và RoleRepo thật; auditor dùng lại của staffEnv.
func newRoleEnv(t *testing.T) *roleEnv {
	t.Helper()
	s := newAssignEnv(t)
	e := &roleEnv{assignEnv: s}
	e.changeRole = command.NewChangeRole(e.tx, e.roles, s.auditor, e.clock)
	return e
}

// role đọc lại vai trò theo mã bằng kết nối riêng trong transaction ngắn,
// ngoài transaction của use case.
func (e *roleEnv) role(t *testing.T, code string) *domain.Role {
	t.Helper()
	var role *domain.Role
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		role, err = e.roles.ForUpdate(ctx, code)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return role
}

func TestChangeRoleChangesPermissionsWithAuditBeforeAfter(t *testing.T) {
	e := newRoleEnv(t)
	// Seed: technical chỉ có [identity.staff.read, identity.audit.read];
	// sales chưa có quyền nào. Đổi sales sang tập quyền gồm cả hai quyền:
	// trước rỗng, sau đúng tập đó theo thứ tự danh mục chuẩn.
	before := e.role(t, "sales")
	if len(before.Permissions()) != 0 {
		t.Fatalf("khởi đầu sales quyền = %v, muốn rỗng", before.Permissions())
	}
	version := before.Version()

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "sales",
		Version:     version,
		Permissions: []string{domain.PermAuditRead, domain.PermStaffRead},
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	got := e.role(t, "sales")
	want := []string{domain.PermStaffRead, domain.PermAuditRead}
	if !slices.Equal(got.Permissions(), want) {
		t.Fatalf("quyền sau đổi = %v, muốn %v", got.Permissions(), want)
	}
	if got.Version() != version+1 {
		t.Fatalf("version = %d, muốn %d (version cũ %d)", got.Version(), version+1, version)
	}

	rows := e.auditRows(t)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1 role_changed: %+v", len(rows), rows)
	}
	r := rows[0]
	targetID := got.ID()
	if r.Action != app.ActionRoleChanged || r.TargetKind != "role" || r.TargetID != targetID ||
		r.TargetName != "Bán hàng và CSKH" || !equalStrings(r.Before, []string{}) ||
		!equalStrings(r.After, want) {
		t.Fatalf("audit row = %+v, muốn role_changed target %s name Bán hàng và CSKH before [] after %v", r, targetID, want)
	}
	if r.ActorID == nil || *r.ActorID != e.ownerID {
		t.Fatalf("ActorID = %v, muốn %s", r.ActorID, e.ownerID)
	}
}

func TestChangeRoleNoChangeWritesNoAuditAndKeepsVersion(t *testing.T) {
	e := newRoleEnv(t)
	// technical khởi đầu đã có [staff.read, audit.read] theo seed.
	role := e.role(t, "technical")
	if !slices.Equal(role.Permissions(), []string{domain.PermStaffRead, domain.PermAuditRead}) {
		t.Fatalf("khởi đầu technical quyền = %v, muốn [staff.read audit.read]", role.Permissions())
	}
	version := role.Version()

	// Gửi lại đúng tập quyền hiện tại (khác thứ tự): SetPermissions chuẩn hóa
	// ra cùng một tập, không nên lưu và không ghi nhật ký.
	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "technical",
		Version:     version,
		Permissions: []string{domain.PermAuditRead, domain.PermStaffRead},
	})
	if err != nil {
		t.Fatalf("Handle không đổi gì: %v", err)
	}

	got := e.role(t, "technical")
	if got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d khi không đổi gì", got.Version(), version)
	}
	if !slices.Equal(got.Permissions(), role.Permissions()) {
		t.Fatalf("quyền = %v, muốn giữ %v", got.Permissions(), role.Permissions())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi khi không đổi gì: %+v", len(rows), rows)
	}
}

func TestChangeRolePrivilegeExceededAddingPermissionActorLacks(t *testing.T) {
	e := newRoleEnv(t)
	// Người quản lý chỉ có identity.staff.manage ở phạm vi toàn hệ thống.
	ctx := currentuser.With(context.Background(), currentuser.User{
		ID:                    e.managerID,
		Kind:                  "staff",
		AuthenticatedAt:       staffNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"*": {domain.PermStaffManage}},
	})
	before := e.role(t, "sales")
	version := before.Version()

	err := e.changeRole.Handle(ctx, command.ChangeRoleInput{
		Code:        "sales",
		Version:     version,
		Permissions: []string{domain.PermStaffRead},
	})
	wantCode(t, err, "privilege_exceeded")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}

	got := e.role(t, "sales")
	if got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d khi bị chặn", got.Version(), version)
	}
	if len(got.Permissions()) != 0 {
		t.Fatalf("quyền = %v, muốn rỗng (không đổi gì)", got.Permissions())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRolePrivilegeExceededRemovingPermissionActorLacks(t *testing.T) {
	e := newRoleEnv(t)
	// technical có [staff.read, audit.read]; actor chỉ thiếu đúng audit.read
	// là quyền bị bỏ (vẫn có role.manage và staff.read của tập mới).
	ctx := currentuser.With(context.Background(), currentuser.User{
		ID:                    e.managerID,
		Kind:                  "staff",
		AuthenticatedAt:       staffNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"*": {domain.PermRoleManage, domain.PermStaffRead}},
	})
	before := e.role(t, "technical")
	version := before.Version()

	err := e.changeRole.Handle(ctx, command.ChangeRoleInput{
		Code:        "technical",
		Version:     version,
		Permissions: []string{domain.PermStaffRead},
	})
	wantCode(t, err, "privilege_exceeded")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}

	got := e.role(t, "technical")
	if got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d", got.Version(), version)
	}
	if !slices.Equal(got.Permissions(), before.Permissions()) {
		t.Fatalf("quyền = %v, muốn giữ %v", got.Permissions(), before.Permissions())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRolePrivilegeExceededScopedOnly(t *testing.T) {
	e := newRoleEnv(t)
	// Quyền chỉ ở wh:kho-hn không bao giờ đạt kiểm Covers (chỉ xét "*").
	ctx := currentuser.With(context.Background(), currentuser.User{
		ID:                    e.managerID,
		Kind:                  "staff",
		AuthenticatedAt:       staffNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"wh:kho-hn": {domain.PermStaffRead, domain.PermRoleManage}},
	})
	before := e.role(t, "sales")

	err := e.changeRole.Handle(ctx, command.ChangeRoleInput{
		Code:        "sales",
		Version:     before.Version(),
		Permissions: []string{domain.PermStaffRead},
	})
	wantCode(t, err, "privilege_exceeded")

	if got := e.role(t, "sales"); len(got.Permissions()) != 0 || got.Version() != before.Version() {
		t.Fatalf("quyền/version = %v/%d, muốn không đổi", got.Permissions(), got.Version())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRoleOwnerIsImmutable(t *testing.T) {
	e := newRoleEnv(t)
	owner := e.role(t, domain.OwnerRole)
	version := owner.Version()

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        domain.OwnerRole,
		Version:     version,
		Permissions: nil,
	})
	wantCode(t, err, "role_immutable")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("role_immutable phải là Conflict, nhận %v", err)
	}

	got := e.role(t, domain.OwnerRole)
	if !slices.Equal(got.Permissions(), domain.Permissions()) {
		t.Fatalf("quyền owner = %v, muốn giữ đủ sáu quyền", got.Permissions())
	}
	if got.Version() != version {
		t.Fatalf("version owner = %d, muốn giữ %d", got.Version(), version)
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRoleStaleVersionConflict(t *testing.T) {
	e := newRoleEnv(t)
	before := e.role(t, "sales")
	version := before.Version()

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "sales",
		Version:     version - 1,
		Permissions: []string{domain.PermStaffRead},
	})
	wantCode(t, err, "conflict")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("version cũ phải là Conflict, nhận %v", err)
	}

	got := e.role(t, "sales")
	if got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d (không đổi gì khi xung đột)", got.Version(), version)
	}
	if len(got.Permissions()) != 0 {
		t.Fatalf("quyền = %v, muốn giữ rỗng", got.Permissions())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi khi xung đột", len(rows))
	}
}

func TestChangeRoleUnknownPermissionIsRejected(t *testing.T) {
	e := newRoleEnv(t)
	before := e.role(t, "sales")

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "sales",
		Version:     before.Version(),
		Permissions: []string{"khong.con.co"},
	})
	wantCode(t, err, "permission_unknown")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Validation {
		t.Fatalf("permission_unknown phải là Validation, nhận %v", err)
	}

	got := e.role(t, "sales")
	if got.Version() != before.Version() || len(got.Permissions()) != 0 {
		t.Fatalf("không đổi gì khi mã quyền lạ: quyền %v version %d", got.Permissions(), got.Version())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRoleNotFoundAndUnauthorized(t *testing.T) {
	e := newRoleEnv(t)

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "khong-ton-tai",
		Version:     1,
		Permissions: nil,
	})
	wantCode(t, err, "not_found")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.NotFound {
		t.Fatalf("mã lạ phải là NotFound, nhận %v", err)
	}

	before := e.role(t, "sales")
	err = e.changeRole.Handle(context.Background(), command.ChangeRoleInput{
		Code:        "sales",
		Version:     before.Version(),
		Permissions: []string{domain.PermStaffRead},
	})
	wantCode(t, err, "unauthorized")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Unauthorized {
		t.Fatalf("unauthorized phải là Unauthorized, nhận %v", err)
	}
	if got := e.role(t, "sales"); got.Version() != before.Version() {
		t.Fatalf("không có người thực hiện không được đổi gì: version %d", got.Version())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeRoleEmptyPermissionsValid(t *testing.T) {
	e := newRoleEnv(t)
	before := e.role(t, "technical")
	version := before.Version()

	err := e.changeRole.Handle(e.ownerCtx(), command.ChangeRoleInput{
		Code:        "technical",
		Version:     version,
		Permissions: nil,
	})
	if err != nil {
		t.Fatalf("Handle đổi sang rỗng: %v", err)
	}

	got := e.role(t, "technical")
	if len(got.Permissions()) != 0 {
		t.Fatalf("quyền = %v, muốn rỗng", got.Permissions())
	}
	if got.Version() != version+1 {
		t.Fatalf("version = %d, muốn %d", got.Version(), version+1)
	}
	rows := e.auditRows(t)
	if len(rows) != 1 || rows[0].Action != app.ActionRoleChanged ||
		!equalStrings(rows[0].Before, []string{domain.PermStaffRead, domain.PermAuditRead}) ||
		len(rows[0].After) != 0 {
		t.Fatalf("audit rows = %+v, muốn role_changed before [staff.read audit.read] after rỗng", rows)
	}
}
