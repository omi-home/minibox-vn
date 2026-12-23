package command

import (
	"context"
	"slices"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ChangeRoleInput là dữ liệu để sửa tập quyền của một vai trò.
type ChangeRoleInput struct {
	// Code là mã vai trò bị sửa.
	Code string
	// Version là version vai trò người gọi đã đọc; cũ hơn version hiện tại thì trả Conflict.
	Version int
	// Permissions là toàn bộ tập quyền mới; rỗng nghĩa là gỡ hết quyền, trùng được gộp và sắp theo danh mục.
	Permissions []string
}

// ChangeRole sửa tập quyền của một vai trò trong một transaction và (khi thật sự
// thay đổi) ghi nhật ký role_changed với mã quyền trước và sau. Không đổi gì thì không lưu và không ghi nhật ký.
type ChangeRole struct {
	tx      app.Transactor
	roles   app.RoleRepository
	auditor app.Auditor
	clock   app.Clock
}

// NewChangeRole tạo use case ChangeRole.
func NewChangeRole(tx app.Transactor, roles app.RoleRepository, auditor app.Auditor, clock app.Clock) *ChangeRole {
	return &ChangeRole{tx: tx, roles: roles, auditor: auditor, clock: clock}
}

// Handle khóa vai trò mục tiêu, kiểm version ngay sau khi đọc (version cũ trả
// Conflict trước mọi phép kiểm quyền), kiểm tập quyền mới hợp lệ (mã ngoài danh
// mục trả domain.ErrPermissionUnknown), rồi kiểm người thực hiện có đủ cả quyền cũ
// lẫn quyền mới ở phạm vi toàn hệ thống (thiếu thì trả domain.ErrPrivilegeExceeded;
// không có người thực hiện trả Unauthorized), sau đó thay tập quyền và ghi nhật ký.
// Mã vai trò không có trả NotFound; vai trò Chủ shop trả domain.ErrRoleImmutable.
// Không đổi gì (sau khi gộp trùng và sắp theo danh mục) thì không lưu, không ghi nhật ký, không tăng version.
func (c *ChangeRole) Handle(ctx context.Context, in ChangeRoleInput) error {
	return c.tx.Do(ctx, func(ctx context.Context) error {
		role, err := c.roles.ForUpdate(ctx, in.Code)
		if err != nil {
			return err
		}
		if role.Code() == domain.OwnerRole {
			return domain.ErrRoleImmutable
		}
		if in.Version != role.Version() {
			return apperr.New(apperr.Conflict, "conflict", "Dữ liệu đã bị thay đổi hoặc đã tồn tại.")
		}
		before := role.Permissions()
		now := c.clock.Now()
		if err := role.SetPermissions(in.Permissions, now); err != nil {
			return err
		}
		after := role.Permissions()
		u, ok := currentuser.From(ctx)
		if !ok {
			return apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")
		}
		if !domain.Covers(u.Permissions, before) || !domain.Covers(u.Permissions, after) {
			return domain.ErrPrivilegeExceeded
		}
		if slices.Equal(before, after) {
			return nil
		}
		if err := c.roles.Save(ctx, role); err != nil {
			return err
		}
		return c.auditor.Write(ctx, audit.Entry{
			Action: app.ActionRoleChanged,
			Target: audit.Party{Kind: "role", ID: role.ID(), Name: role.Name()},
			Before: before,
			After:  after,
		})
	})
}
