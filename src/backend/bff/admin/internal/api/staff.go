package api

import (
	"context"
	"encoding/json"
	"net/http"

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
