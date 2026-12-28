package api

import (
	"context"

	"github.com/oapi-codegen/runtime/types"

	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
)

// roleResponse đổi một RoleView thành gen.Role.
func roleResponse(v query.RoleView) gen.Role {
	holders := make([]gen.RoleHolder, 0, len(v.Holders))
	for _, h := range v.Holders {
		holders = append(holders, gen.RoleHolder{
			Id: types.UUID(h.ID), DisplayName: h.DisplayName,
			Farms: h.Farms, Warehouses: h.Warehouses,
		})
	}
	return gen.Role{
		Code:        v.Code,
		Name:        v.Name,
		Description: v.Description,
		Limitation:  v.Limitation,
		Permissions: v.Permissions,
		HolderCount: v.HolderCount,
		Version:     v.Version,
		Holders:     holders,
	}
}

// ListRoles trả danh sách mọi vai trò theo thứ tự position; holders mỗi vai
// trò luôn là mảng rỗng. Route khai quyền identity.role.read ở phạm vi toàn
// hệ thống trong routes.
func (s *server) ListRoles(ctx context.Context, _ gen.ListRolesRequestObject) (gen.ListRolesResponseObject, error) {
	items, err := s.deps.Roles.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Role, 0, len(items))
	for _, v := range items {
		out = append(out, roleResponse(v))
	}
	return gen.ListRoles200JSONResponse{Items: out}, nil
}

// GetRole trả một vai trò theo mã kèm người giữ và phạm vi; mã lạ trả
// NotFound từ reader. Route khai quyền identity.role.read ở phạm vi toàn
// hệ thống trong routes.
func (s *server) GetRole(ctx context.Context, req gen.GetRoleRequestObject) (gen.GetRoleResponseObject, error) {
	v, err := s.deps.Roles.Get(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	return gen.GetRole200JSONResponse(roleResponse(v)), nil
}

// ChangeRole thay toàn bộ tập quyền của một vai trò; route khai quyền
// identity.role.manage và step-up trong routes. Vai trò Chủ shop trả
// Conflict role_immutable, mã quyền lạ trả 400 permission_unknown,
// version cũ trả Conflict, vượt quyền của mình trả 403 privilege_exceeded.
func (s *server) ChangeRole(ctx context.Context, req gen.ChangeRoleRequestObject) (gen.ChangeRoleResponseObject, error) {
	err := s.deps.ChangeRole.Handle(ctx, command.ChangeRoleInput{
		Code:        req.Code,
		Version:     req.Body.Version,
		Permissions: req.Body.Permissions,
	})
	if err != nil {
		return nil, err
	}
	return gen.ChangeRole204Response{}, nil
}
