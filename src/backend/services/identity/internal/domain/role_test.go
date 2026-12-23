package domain_test

import (
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
)

func restoreRole(code string, permissions []string) *domain.Role {
	return domain.RestoreRole(uuid.New(), code, "Tên "+code, "Mô tả", "Giới hạn", permissions, 1, t0)
}

func TestRolePermissionCatalogue(t *testing.T) {
	want := []string{
		"identity.staff.read",
		"identity.staff.manage",
		"identity.assignment.manage",
		"identity.role.read",
		"identity.role.manage",
		"identity.audit.read",
	}
	if got := domain.Permissions(); !slices.Equal(got, want) {
		t.Fatalf("Permissions() = %v, want %v", got, want)
	}
	constants := []string{
		domain.PermStaffRead, domain.PermStaffManage, domain.PermAssignmentManage,
		domain.PermRoleRead, domain.PermRoleManage, domain.PermAuditRead,
	}
	if !slices.Equal(constants, want) {
		t.Fatalf("hằng quyền = %v, want %v", constants, want)
	}
	if domain.OwnerRole != "owner" {
		t.Fatalf("OwnerRole = %q, want owner", domain.OwnerRole)
	}
	// Permissions() trả bản sao: sửa kết quả không làm hỏng danh mục.
	got := domain.Permissions()
	got[0] = "x.y.z"
	if first := domain.Permissions()[0]; first != domain.PermStaffRead {
		t.Fatalf("sửa bản trả về làm hỏng danh mục: %q", first)
	}
}

func TestRoleErrorCodes(t *testing.T) {
	if domain.ErrRoleImmutable.Code != "role_immutable" || domain.ErrRoleImmutable.Kind != apperr.Conflict {
		t.Fatalf("ErrRoleImmutable = %v (%v)", domain.ErrRoleImmutable.Code, domain.ErrRoleImmutable.Kind)
	}
	if domain.ErrPermissionUnknown.Code != "permission_unknown" || domain.ErrPermissionUnknown.Kind != apperr.Validation {
		t.Fatalf("ErrPermissionUnknown = %v (%v)", domain.ErrPermissionUnknown.Code, domain.ErrPermissionUnknown.Kind)
	}
	if domain.ErrPrivilegeExceeded.Code != "privilege_exceeded" || domain.ErrPrivilegeExceeded.Kind != apperr.Forbidden {
		t.Fatalf("ErrPrivilegeExceeded = %v (%v)", domain.ErrPrivilegeExceeded.Code, domain.ErrPrivilegeExceeded.Kind)
	}
}

func TestRoleSetPermissionsOwnerImmutable(t *testing.T) {
	owner := restoreRole(domain.OwnerRole, domain.Permissions())
	later := t0.Add(time.Hour)
	err := owner.SetPermissions([]string{domain.PermStaffRead}, later)
	ae := mustAppErr(t, err)
	if ae.Code != "role_immutable" || ae.Kind != apperr.Conflict {
		t.Fatalf("err = %v (%v), want role_immutable Conflict", ae.Code, ae.Kind)
	}
	if got := owner.Permissions(); !slices.Equal(got, domain.Permissions()) {
		t.Fatalf("owner bị đổi quyền: %v", got)
	}
	if !owner.UpdatedAt().Equal(t0) {
		t.Fatalf("UpdatedAt đổi khi bị từ chối: %v", owner.UpdatedAt())
	}
}

func TestRoleSetPermissionsUnknownCode(t *testing.T) {
	role := restoreRole("warehouse", []string{domain.PermStaffRead})
	later := t0.Add(time.Hour)
	err := role.SetPermissions([]string{domain.PermAuditRead, "identity.unknown", domain.PermStaffRead}, later)
	ae := mustAppErr(t, err)
	if ae.Code != "permission_unknown" || ae.Kind != apperr.Validation {
		t.Fatalf("err = %v (%v), want permission_unknown Validation", ae.Code, ae.Kind)
	}
	if got := role.Permissions(); !slices.Equal(got, []string{domain.PermStaffRead}) {
		t.Fatalf("mã lạ làm đổi quyền: %v", got)
	}
	if !role.UpdatedAt().Equal(t0) {
		t.Fatalf("UpdatedAt đổi khi bị từ chối: %v", role.UpdatedAt())
	}
}

func TestRoleSetPermissionsDeduplicatesAndSorts(t *testing.T) {
	role := restoreRole("warehouse", nil)
	later := t0.Add(time.Hour)
	err := role.SetPermissions([]string{
		domain.PermAuditRead, domain.PermStaffRead, domain.PermAuditRead, domain.PermRoleRead,
	}, later)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{domain.PermStaffRead, domain.PermRoleRead, domain.PermAuditRead}
	if got := role.Permissions(); !slices.Equal(got, want) {
		t.Fatalf("Permissions() = %v, want %v (gộp trùng, sắp theo danh mục)", got, want)
	}
	if !role.UpdatedAt().Equal(later) {
		t.Fatalf("UpdatedAt = %v, want %v", role.UpdatedAt(), later)
	}
	if role.Version() != 1 {
		t.Fatalf("Version = %d, SetPermissions không tăng version", role.Version())
	}
}

func TestRoleSetPermissionsEmptyIsValid(t *testing.T) {
	role := restoreRole("warehouse", []string{domain.PermStaffRead})
	if err := role.SetPermissions(nil, t0.Add(time.Hour)); err != nil {
		t.Fatalf("danh sách rỗng phải hợp lệ: %v", err)
	}
	if got := role.Permissions(); len(got) != 0 {
		t.Fatalf("Permissions() = %v, want rỗng", got)
	}
}

func TestRoleRestoreGettersAndSaved(t *testing.T) {
	id := uuid.New()
	role := domain.RestoreRole(id, "warehouse", "Nhân viên kho", "Mô tả kho", "Giới hạn kho",
		[]string{domain.PermStaffRead, domain.PermRoleRead}, 3, t0)
	if role.ID() != id || role.Code() != "warehouse" || role.Name() != "Nhân viên kho" ||
		role.Description() != "Mô tả kho" || role.Limitation() != "Giới hạn kho" {
		t.Fatalf("getter không khớp: %+v", role)
	}
	if got := role.Permissions(); !slices.Equal(got, []string{domain.PermStaffRead, domain.PermRoleRead}) {
		t.Fatalf("Permissions() = %v", got)
	}
	if role.Version() != 3 || !role.UpdatedAt().Equal(t0) {
		t.Fatalf("Version/UpdatedAt = %d/%v", role.Version(), role.UpdatedAt())
	}
	role.Saved(4)
	if role.Version() != 4 {
		t.Fatalf("Saved(4): Version = %d", role.Version())
	}
}
