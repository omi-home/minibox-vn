package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/oapi-codegen/runtime/types"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
)

// staffResponse đổi một Staff của identity thành gen.Staff để trả về trình duyệt.
func staffResponse(v identity.Staff) gen.Staff {
	assignments := make([]gen.StaffAssignment, 0, len(v.Assignments))
	for _, a := range v.Assignments {
		assignments = append(assignments, gen.StaffAssignment{
			RoleCode: a.RoleCode, RoleName: a.RoleName,
			Farms: a.Farms, Warehouses: a.Warehouses,
		})
	}
	return gen.Staff{
		Id:              v.Id,
		DisplayName:     v.DisplayName,
		Email:           v.Email,
		Status:          gen.StaffStatus(v.Status),
		MfaEnabled:      v.MfaEnabled,
		LastSignInAt:    v.LastSignInAt,
		Version:         v.Version,
		LastActiveOwner: v.LastActiveOwner,
		Assignments:     assignments,
	}
}

// staffListResponse đổi StaffList của identity thành gen.StaffList để trả về trình duyệt.
func staffListResponse(v identity.StaffList) gen.StaffList {
	items := make([]gen.Staff, 0, len(v.Items))
	for _, item := range v.Items {
		items = append(items, staffResponse(item))
	}
	return gen.StaffList{Items: items}
}

// ListStaff chuyển danh sách nhân viên của identity về trình duyệt: bearer
// mang access token của phiên đã qua authorized; 403 và 404 được giữ
// nguyên mã bởi forward; response không chứa token.
func (s *server) ListStaff(w http.ResponseWriter, r *http.Request) {
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ListStaff(ctx, bearer)
	}, func(resp *http.Response) error {
		var out identity.StaffList
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(staffListResponse(out))
	})
}

// GetStaff chuyển chi tiết một nhân viên của identity về trình duyệt:
// bearer mang access token của phiên đã qua authorized; 403 và 404 được
// giữ nguyên mã bởi forward; response không chứa token.
func (s *server) GetStaff(w http.ResponseWriter, r *http.Request, id types.UUID) {
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.GetStaff(ctx, id, bearer)
	}, func(resp *http.Response) error {
		var out identity.Staff
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(staffResponse(out))
	})
}

// activationURL dựng link kích hoạt một lần từ origin của app admin và
// token dạng gốc identity vừa trả; link này không được ghi nhật ký.
func (s *server) activationURL(token string) string {
	return strings.TrimRight(s.deps.Origin, "/") + "/activate#token=" + token
}

// assignmentInputs đổi AssignmentInput của hợp đồng BFF thành phân công
// để gửi tới identity: vắng mặt vẫn là vắng mặt.
func assignmentInputs(inputs []gen.AssignmentInput) []identity.AssignmentInput {
	out := make([]identity.AssignmentInput, 0, len(inputs))
	for _, in := range inputs {
		out = append(out, identity.AssignmentInput{
			RoleCode:   in.RoleCode,
			Farms:      in.Farms,
			Warehouses: in.Warehouses,
		})
	}
	return out
}

// CreateStaff tạo nhân viên mới qua identity rồi dựng activationUrl từ
// origin của app admin và token dạng gốc identity trả về, kèm id vừa tạo:
// bearer mang access token của phiên đã qua authorized; Idempotency-Key của
// trình duyệt được chuyển tiếp nguyên, không gửi thì tự sinh một UUID mới;
// lỗi của identity (thiếu quyền, step_up_required, email đã dùng) được giữ
// nguyên mã bởi forward, step_up_required giữ cookie; link không được ghi
// nhật ký.
func (s *server) CreateStaff(w http.ResponseWriter, r *http.Request, params gen.CreateStaffParams) {
	var body gen.CreateStaffRequest
	if !decodeBody(w, r, &body) {
		return
	}
	req := identity.CreateStaffJSONRequestBody{
		DisplayName: body.DisplayName,
		Email:       body.Email,
	}
	if body.Assignments != nil {
		inputs := assignmentInputs(*body.Assignments)
		req.Assignments = &inputs
	}
	forward := &identity.CreateStaffParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.CreateStaff(ctx, forward, req, bearer)
	}, func(resp *http.Response) error {
		var out identity.CreatedStaff
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		return json.NewEncoder(w).Encode(gen.CreatedStaff{
			Id:            out.Id,
			ActivationUrl: s.activationURL(out.ActivationToken),
		})
	})
}

// ChangeAssignments thay toàn bộ phân công của một nhân viên qua identity
// rồi trả 204 không body: bearer mang access token của phiên đã qua
// authorized; Idempotency-Key của trình duyệt được chuyển tiếp nguyên, không
// gửi thì tự sinh một UUID mới; lỗi của identity (step_up_required, version
// cũ, gỡ chủ shop cuối cùng) được giữ nguyên mã bởi forward, step_up_required
// giữ cookie.
func (s *server) ChangeAssignments(w http.ResponseWriter, r *http.Request, id types.UUID, params gen.ChangeAssignmentsParams) {
	var body gen.ChangeAssignmentsRequest
	if !decodeBody(w, r, &body) {
		return
	}
	req := identity.ChangeAssignmentsJSONRequestBody{
		Version:     body.Version,
		Assignments: assignmentInputs(body.Assignments),
	}
	forward := &identity.ChangeAssignmentsParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ChangeAssignments(ctx, id, forward, req, bearer)
	}, func(resp *http.Response) error {
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}

// LockStaff khóa một nhân viên qua identity rồi trả 204 không body: bearer
// mang access token của phiên đã qua authorized; Idempotency-Key của trình
// duyệt được chuyển tiếp nguyên, không gửi thì tự sinh một UUID mới; lỗi của
// identity (step_up_required, khóa chủ shop cuối cùng) được giữ nguyên mã
// bởi forward, step_up_required giữ cookie.
func (s *server) LockStaff(w http.ResponseWriter, r *http.Request, id types.UUID, params gen.LockStaffParams) {
	forward := &identity.LockStaffParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.LockStaff(ctx, id, forward, bearer)
	}, func(resp *http.Response) error {
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}

// UnlockStaff mở khóa một nhân viên qua identity rồi trả 204 không body:
// bearer mang access token của phiên đã qua authorized; Idempotency-Key của
// trình duyệt được chuyển tiếp nguyên, không gửi thì tự sinh một UUID mới;
// lỗi của identity (step_up_required, tài khoản không ở trạng thái đã khóa)
// được giữ nguyên mã bởi forward, step_up_required giữ cookie.
func (s *server) UnlockStaff(w http.ResponseWriter, r *http.Request, id types.UUID, params gen.UnlockStaffParams) {
	forward := &identity.UnlockStaffParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.UnlockStaff(ctx, id, forward, bearer)
	}, func(resp *http.Response) error {
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}

// ResetStaff cấp lại link kích hoạt cho một nhân viên qua identity rồi
// dựng activationUrl từ origin của app admin và token dạng gốc identity
// trả về: bearer mang access token của phiên đã qua authorized;
// Idempotency-Key của trình duyệt được chuyển tiếp nguyên, không gửi thì tự
// sinh một UUID mới; lỗi của identity (step_up_required, cấp lại link của
// chủ shop cuối cùng) được giữ nguyên mã bởi forward, step_up_required giữ
// cookie; link không được ghi nhật ký.
func (s *server) ResetStaff(w http.ResponseWriter, r *http.Request, id types.UUID, params gen.ResetStaffParams) {
	forward := &identity.ResetStaffParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ResetStaff(ctx, id, forward, bearer)
	}, func(resp *http.Response) error {
		var out identity.StaffActivationLink
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(gen.StaffActivationLink{
			ActivationUrl: s.activationURL(out.ActivationToken),
		})
	})
}
