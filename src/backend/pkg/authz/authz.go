// Package authz kiểm quyền theo phạm vi và xác thực gần đây cho người dùng đã xác thực.
package authz

import (
	"context"
	"time"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
)

// Global là khóa phạm vi toàn hệ thống trong Permissions của người dùng.
const Global = "*"

// StepUpMaxAge là độ tuổi tối đa của lần xác thực gần nhất cho thao tác nhạy cảm.
const StepUpMaxAge = 5 * time.Minute

var (
	errUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Chưa xác thực.")
	errMFARequired  = apperr.New(apperr.Forbidden, "mfa_required", "Phiên của nhân viên cần xác thực MFA.")
	errForbidden    = apperr.New(apperr.Forbidden, "forbidden", "Không đủ quyền.")
	errStepUp       = apperr.New(apperr.StepUpRequired, "step_up_required", "Cần xác thực lại gần đây.")
)

// MFA kiểm người dùng trong ctx đã xác thực đầy đủ: chưa có người dùng trả
// Unauthorized; mọi Kind khác "customer" thiếu "mfa" trong amr trả Forbidden
// "mfa_required"; chỉ customer được miễn.
func MFA(ctx context.Context) error {
	u, ok := currentuser.From(ctx)
	if !ok {
		return errUnauthorized
	}
	if u.Kind != "customer" && !hasMethod(u, "mfa") {
		return errMFARequired
	}
	return nil
}

// Ensure kiểm người dùng trong ctx có quyền perm ở scope: gọi MFA trước, rồi
// chấp nhận khi perm có trong Permissions["*"] hoặc Permissions[scope].
// Quyền ghi ở một scope cụ thể không suy ra được cho scope khác, kể cả "*".
// Không có người dùng trả Unauthorized; thiếu MFA trả Forbidden "mfa_required";
// thiếu quyền trả Forbidden "forbidden".
func Ensure(ctx context.Context, perm, scope string) error {
	if err := MFA(ctx); err != nil {
		return err
	}
	u, _ := currentuser.From(ctx)
	if hasPermission(u.Permissions[Global], perm) || hasPermission(u.Permissions[scope], perm) {
		return nil
	}
	return errForbidden
}

// RecentMFA kiểm lần xác thực gần nhất của người dùng trong ctx đủ mới và có MFA:
// amr chứa "mfa" và now - AuthenticatedAt <= maxAge (đúng maxAge còn đạt).
// Không có người dùng trả Unauthorized; thiếu một trong hai điều kiện trả
// StepUpRequired "step_up_required". Áp cho mọi loại tài khoản.
func RecentMFA(ctx context.Context, now time.Time, maxAge time.Duration) error {
	u, ok := currentuser.From(ctx)
	if !ok {
		return errUnauthorized
	}
	if hasMethod(u, "mfa") && now.Sub(u.AuthenticatedAt) <= maxAge {
		return nil
	}
	return errStepUp
}

func hasMethod(u currentuser.User, method string) bool {
	for _, m := range u.AuthenticationMethods {
		if m == method {
			return true
		}
	}
	return false
}

func hasPermission(permissions []string, perm string) bool {
	for _, p := range permissions {
		if p == perm {
			return true
		}
	}
	return false
}
