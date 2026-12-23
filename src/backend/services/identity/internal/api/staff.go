package api

import (
	"context"

	"uuid"

	"github.com/oapi-codegen/runtime/types"

	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/query"
)

// staffResponse đổi một StaffView thành gen.Staff.
func staffResponse(v query.StaffView) gen.Staff {
	assignments := make([]gen.StaffAssignment, 0, len(v.Assignments))
	for _, a := range v.Assignments {
		assignments = append(assignments, gen.StaffAssignment{
			RoleCode: a.RoleCode, RoleName: a.RoleName,
			Farms: a.Farms, Warehouses: a.Warehouses,
		})
	}
	return gen.Staff{
		Id:              types.UUID(v.ID),
		DisplayName:     v.DisplayName,
		Email:           v.Email,
		Status:          gen.StaffStatus(v.Status),
		MfaEnabled:      v.MFAEnabled,
		LastSignInAt:    v.LastSignInAt,
		Version:         v.Version,
		LastActiveOwner: v.LastActiveOwner,
		Assignments:     assignments,
	}
}

// ListStaff trả danh sách mọi nhân viên theo tên hiển thị tăng dần.
// Route khai quyền identity.staff.read ở phạm vi toàn hệ thống trong routes.
func (s *server) ListStaff(ctx context.Context, _ gen.ListStaffRequestObject) (gen.ListStaffResponseObject, error) {
	items, err := s.deps.Staff.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Staff, 0, len(items))
	for _, v := range items {
		out = append(out, staffResponse(v))
	}
	return gen.ListStaff200JSONResponse{Items: out}, nil
}

// GetStaff trả một nhân viên theo id; id của khách hoặc không tồn tại trả
// NotFound từ reader. Route khai quyền identity.staff.read ở phạm vi toàn
// hệ thống trong routes.
func (s *server) GetStaff(ctx context.Context, req gen.GetStaffRequestObject) (gen.GetStaffResponseObject, error) {
	v, err := s.deps.Staff.Get(ctx, uuid.UUID(req.Id))
	if err != nil {
		return nil, err
	}
	return gen.GetStaff200JSONResponse(staffResponse(v)), nil
}
