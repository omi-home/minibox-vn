package command

import (
	"context"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// errUnauthorized báo thiếu người thực hiện trong ctx hoặc tài khoản không
// tồn tại / không đăng nhập được. Cùng Detail với tầng xác thực access token
// để client không phân biệt được.
var errUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")

// ensureCoversRoles kiểm người thực hiện trong ctx có đủ mọi quyền của các vai trò giao cho theo assignments.
// assignments được tra cứu trong danh mục roles; mã vai trò không có trả domain.ErrAssignmentInvalid.
// Người thực hiện là currentuser trong ctx; thiếu một quyền toàn hệ thống của vai trò được giao thì trả
// domain.ErrPrivilegeExceeded. Không có người thực hiện trả apperr Unauthorized.
func ensureCoversRoles(ctx context.Context, roles app.RoleRepository, assignments []domain.Assignment) error {
	u, ok := currentuser.From(ctx)
	if !ok {
		return errUnauthorized
	}
	if len(assignments) == 0 {
		return nil
	}
	all, err := roles.All(ctx)
	if err != nil {
		return err
	}
	byCode := make(map[string]*domain.Role, len(all))
	for _, r := range all {
		byCode[r.Code()] = r
	}
	for _, a := range assignments {
		r, ok := byCode[a.RoleCode]
		if !ok {
			return domain.ErrAssignmentInvalid
		}
		if !domain.Covers(u.Permissions, r.Permissions()) {
			return domain.ErrPrivilegeExceeded
		}
	}
	return nil
}

// ensureCoversGrants kiểm người thực hiện trong ctx có đủ mọi quyền của các grants:
// mỗi grant phải có mọi quyền của nó ở phạm vi toàn hệ thống ("*") hay không;
// không đạt thì trả domain.ErrPrivilegeExceeded. Không có người thực hiện trả apperr Unauthorized.
func ensureCoversGrants(ctx context.Context, grants []domain.Grant) error {
	u, ok := currentuser.From(ctx)
	if !ok {
		return errUnauthorized
	}
	for _, g := range grants {
		if !domain.Covers(u.Permissions, g.Permissions) {
			return domain.ErrPrivilegeExceeded
		}
	}
	return nil
}
