package domain

// Mã quyền của vai trò nhân viên; vai trò Chủ shop luôn có mọi quyền.
const (
	// PermStaffRead là quyền đọc thông tin nhân viên.
	PermStaffRead = "identity.staff.read"
	// PermStaffManage là quyền tạo, khóa và cấp lại liên kết kích hoạt nhân viên.
	PermStaffManage = "identity.staff.manage"
	// PermAssignmentManage là quyền phân công vai trò và phạm vi cho nhân viên.
	PermAssignmentManage = "identity.assignment.manage"
	// PermRoleRead là quyền đọc vai trò và người giữ vai trò.
	PermRoleRead = "identity.role.read"
	// PermRoleManage là quyền sửa tập quyền của vai trò.
	PermRoleManage = "identity.role.manage"
	// PermAuditRead là quyền đọc nhật ký.
	PermAuditRead = "identity.audit.read"
)

// OwnerRole là mã vai trò Chủ shop; luôn có đủ mọi quyền và không sửa được.
const OwnerRole = "owner"

// permissions là danh mục quyền theo thứ tự chuẩn dùng để sắp xếp.
var permissions = []string{
	PermStaffRead, PermStaffManage, PermAssignmentManage,
	PermRoleRead, PermRoleManage, PermAuditRead,
}

// Permissions trả danh mục mã quyền, theo thứ tự chuẩn.
func Permissions() []string {
	return append([]string(nil), permissions...)
}

// permissionRank trả hạng của mã quyền trong danh mục, -1 khi mã lạ.
func permissionRank(code string) int {
	for i, p := range permissions {
		if p == code {
			return i
		}
	}
	return -1
}

// orderPermissions sắp xếp mã quyền theo danh mục.
func orderPermissions(codes []string) []string {
	rank := make(map[string]int, len(permissions))
	for i, p := range permissions {
		rank[p] = i
	}
	out := append([]string(nil), codes...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank[out[j]] < rank[out[j-1]]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
