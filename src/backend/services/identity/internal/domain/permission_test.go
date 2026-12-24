package domain_test

import (
	"slices"
	"testing"

	"minibox/services/identity/internal/domain"
)

func TestPermissions(t *testing.T) {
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
