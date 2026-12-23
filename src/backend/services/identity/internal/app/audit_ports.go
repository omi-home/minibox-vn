// Package app chứa use case của identity và các port mà adapter phải cài.
package app

import (
	"context"

	"minibox/pkg/audit"
)

// Auditor ghi một dòng nhật ký trong transaction của ctx.
type Auditor interface {
	// Write ghi entry vào audit_log; lỗi làm transaction rollback.
	Write(ctx context.Context, entry audit.Entry) error
}

// ActionLogin là mã thao tác đăng nhập thành công.
const ActionLogin = "login"

// ActionLoginFailed là mã thao tác đăng nhập thất bại.
const ActionLoginFailed = "login_failed"

// ActionMFAEnrolled là mã thao tác đăng ký MFA xong.
const ActionMFAEnrolled = "mfa_enrolled"

// ActionPasswordChanged là mã thao tác đổi mật khẩu.
const ActionPasswordChanged = "password_changed"

// ActionMFAFailed là mã thao tác nhập sai mã xác thực hai lớp.
const ActionMFAFailed = "mfa_failed"

// ActionStaffCreated là mã thao tác tạo tài khoản nhân viên.
const ActionStaffCreated = "staff_created"

// ActionStaffLocked là mã thao tác khóa tài khoản nhân viên.
const ActionStaffLocked = "staff_locked"

// ActionStaffUnlocked là mã thao tác mở khóa tài khoản nhân viên.
const ActionStaffUnlocked = "staff_unlocked"

// ActionLinkIssued là mã thao tác cấp link kích hoạt.
const ActionLinkIssued = "link_issued"

// ActionAssignmentChanged là mã thao tác đổi phân công vai trò.
const ActionAssignmentChanged = "assignment_changed"

// ActionRoleChanged là mã thao tác đổi quyền của vai trò.
const ActionRoleChanged = "role_changed"
