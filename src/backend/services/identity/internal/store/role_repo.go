package store

import (
	"context"

	"uuid"

	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"
)

// RoleRepo lưu vai trò mẫu và tập quyền của nó trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type RoleRepo struct{}

// NewRoleRepo tạo RoleRepo.
func NewRoleRepo() *RoleRepo { return &RoleRepo{} }

func roleFromRow(ctx context.Context, row db.Role) (*domain.Role, error) {
	perms, err := queries(ctx).ListRolePermissions(ctx, row.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	return domain.RestoreRole(row.ID, row.Code, row.Name, row.Description, row.Limitation,
		perms, int(row.Version), utc(row.UpdatedAt)), nil
}

// All đọc mọi vai trò theo position tăng dần, kèm tập quyền hiện tại bằng đúng hai câu SQL.
func (r *RoleRepo) All(ctx context.Context) ([]*domain.Role, error) {
	q := queries(ctx)
	rows, err := q.ListRoles(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	perms, err := q.ListAllRolePermissions(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	byRole := make(map[uuid.UUID][]string, len(rows))
	for _, p := range perms {
		byRole[p.RoleID] = append(byRole[p.RoleID], p.PermissionCode)
	}
	out := make([]*domain.Role, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.RestoreRole(row.ID, row.Code, row.Name, row.Description, row.Limitation,
			byRole[row.ID], int(row.Version), utc(row.UpdatedAt)))
	}
	return out, nil
}

// ForUpdate đọc và khóa vai trò theo mã kèm tập quyền; không có trả NotFound.
func (r *RoleRepo) ForUpdate(ctx context.Context, code string) (*domain.Role, error) {
	row, err := queries(ctx).GetRoleForUpdate(ctx, code)
	if err != nil {
		return nil, mapErr(err)
	}
	return roleFromRow(ctx, row)
}

// Save cập nhật vai trò trước theo khóa lạc quan, rồi xóa và chèn lại role_permission;
// version cũ trả Conflict mà không đổi quyền. Thành công thì gọi role.Saved.
func (r *RoleRepo) Save(ctx context.Context, role *domain.Role) error {
	q := queries(ctx)
	n, err := q.UpdateRole(ctx, db.UpdateRoleParams{
		ID: role.ID(), UpdatedAt: ts(role.UpdatedAt()), Version: int32(role.Version()),
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return errConflict
	}
	if err := q.DeleteRolePermissions(ctx, role.ID()); err != nil {
		return mapErr(err)
	}
	for _, perm := range role.Permissions() {
		if err := q.InsertRolePermission(ctx, db.InsertRolePermissionParams{
			ID: newID(), RoleID: role.ID(), PermissionCode: perm, CreatedAt: ts(role.UpdatedAt()),
		}); err != nil {
			return mapErr(err)
		}
	}
	role.Saved(role.Version() + 1)
	return nil
}
