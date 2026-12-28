package api

import (
	"context"

	"uuid"

	"github.com/oapi-codegen/runtime/types"

	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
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

// assignments đổi AssignmentInput của hợp đồng thành phân công của miền.
func assignments(inputs []gen.AssignmentInput) []domain.Assignment {
	out := make([]domain.Assignment, 0, len(inputs))
	for _, in := range inputs {
		a := domain.Assignment{RoleCode: in.RoleCode}
		if in.Farms != nil {
			a.Farms = *in.Farms
		}
		if in.Warehouses != nil {
			a.Warehouses = *in.Warehouses
		}
		out = append(out, a)
	}
	return out
}

// createStaffExtraPermission đòi thêm quyền identity.assignment.manage khi yêu
// cầu tạo nhân viên có phân công khác rỗng.
func createStaffExtraPermission(request any) string {
	body := request.(gen.CreateStaffRequestObject).Body
	if body.Assignments == nil || len(*body.Assignments) == 0 {
		return ""
	}
	return domain.PermAssignmentManage
}

// CreateStaff tạo nhân viên mới ở trạng thái pending và trả token kích hoạt
// dạng gốc một lần, không log. Route khai trong routes quyền
// identity.staff.manage, quyền identity.assignment.manage khi có phân công
// (createStaffExtraPermission) và step-up.
func (s *server) CreateStaff(ctx context.Context, req gen.CreateStaffRequestObject) (gen.CreateStaffResponseObject, error) {
	var inputs []gen.AssignmentInput
	if req.Body.Assignments != nil {
		inputs = *req.Body.Assignments
	}
	out, err := s.deps.CreateStaff.Handle(ctx, command.CreateStaffInput{
		DisplayName: req.Body.DisplayName,
		Email:       req.Body.Email,
		Assignments: assignments(inputs),
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateStaff201JSONResponse{
		Id:              types.UUID(out.ID),
		ActivationToken: out.ActivationToken,
	}, nil

}

// ChangeAssignments thay toàn bộ phân công của một nhân viên; route khai
// quyền identity.assignment.manage và step-up trong routes. Version cũ trả
// Conflict từ use case.
func (s *server) ChangeAssignments(ctx context.Context, req gen.ChangeAssignmentsRequestObject) (gen.ChangeAssignmentsResponseObject, error) {
	err := s.deps.ChangeAssignments.Handle(ctx, command.ChangeAssignmentsInput{
		AccountID:   uuid.UUID(req.Id),
		Version:     req.Body.Version,
		Assignments: assignments(req.Body.Assignments),
	})
	if err != nil {
		return nil, err
	}
	return gen.ChangeAssignments204Response{}, nil
}

// LockStaff khóa một nhân viên và thu hồi mọi phiên của người đó; route khai
// quyền identity.staff.manage và step-up trong routes. Khóa chủ shop cuối
// cùng trả Conflict last_owner từ use case.
func (s *server) LockStaff(ctx context.Context, req gen.LockStaffRequestObject) (gen.LockStaffResponseObject, error) {
	if err := s.deps.LockStaff.Lock(ctx, uuid.UUID(req.Id)); err != nil {
		return nil, err
	}
	return gen.LockStaff204Response{}, nil
}

// UnlockStaff mở khóa một nhân viên đã khóa; route khai quyền
// identity.staff.manage và step-up trong routes.
func (s *server) UnlockStaff(ctx context.Context, req gen.UnlockStaffRequestObject) (gen.UnlockStaffResponseObject, error) {
	if err := s.deps.LockStaff.Unlock(ctx, uuid.UUID(req.Id)); err != nil {
		return nil, err
	}
	return gen.UnlockStaff204Response{}, nil
}

// ResetStaff cấp lại link kích hoạt cho một nhân viên và trả token dạng gốc
// một lần, không log; route khai quyền identity.staff.manage và step-up
// trong routes. Cấp lại link của chủ shop cuối cùng trả Conflict last_owner
// từ use case.
func (s *server) ResetStaff(ctx context.Context, req gen.ResetStaffRequestObject) (gen.ResetStaffResponseObject, error) {
	out, err := s.deps.ResetStaff.Handle(ctx, uuid.UUID(req.Id))
	if err != nil {
		return nil, err
	}
	return gen.ResetStaff200JSONResponse{ActivationToken: out.ActivationToken}, nil
}
