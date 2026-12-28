package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/oapi-codegen/runtime/types"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
)

// roleResponse đổi một Role của identity thành gen.Role để trả về trình duyệt.
func roleResponse(v identity.Role) gen.Role {
	holders := make([]gen.RoleHolder, 0, len(v.Holders))
	for _, h := range v.Holders {
		holders = append(holders, gen.RoleHolder{
			Id: h.Id, DisplayName: h.DisplayName,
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

// roleListResponse đổi RoleList của identity thành gen.RoleList để trả về trình duyệt.
func roleListResponse(v identity.RoleList) gen.RoleList {
	items := make([]gen.Role, 0, len(v.Items))
	for _, item := range v.Items {
		items = append(items, roleResponse(item))
	}
	return gen.RoleList{Items: items}
}

// ListRoles chuyển danh sách vai trò của identity về trình duyệt: bearer
// mang access token của phiên đã qua authorized; 403 được giữ nguyên mã
// bởi forward; response không chứa token.
func (s *server) ListRoles(w http.ResponseWriter, r *http.Request) {
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ListRoles(ctx, bearer)
	}, func(resp *http.Response) error {
		var out identity.RoleList
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(roleListResponse(out))
	})
}

// GetRole chuyển chi tiết một vai trò của identity về trình duyệt kèm
// người giữ: bearer mang access token của phiên đã qua authorized; 403
// và 404 được giữ nguyên mã bởi forward; response không chứa token.
func (s *server) GetRole(w http.ResponseWriter, r *http.Request, code string) {
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.GetRole(ctx, code, bearer)
	}, func(resp *http.Response) error {
		var out identity.Role
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(roleResponse(out))
	})
}

// ChangeRole thay toàn bộ tập quyền của một vai trò qua identity rồi trả
// 204 không body: bearer mang access token của phiên đã qua authorized;
// Idempotency-Key của trình duyệt được chuyển tiếp nguyên, không gửi thì tự
// sinh một UUID mới; lỗi của identity (step_up_required giữ cookie,
// role_immutable, version cũ) được giữ nguyên mã bởi forward.
func (s *server) ChangeRole(w http.ResponseWriter, r *http.Request, code string, params gen.ChangeRoleParams) {
	var body gen.ChangeRoleRequest
	if !decodeBody(w, r, &body) {
		return
	}
	req := identity.ChangeRoleJSONRequestBody{
		Version:     body.Version,
		Permissions: body.Permissions,
	}
	forward := &identity.ChangeRoleParams{IdempotencyKey: idempotencyKey((*types.UUID)(params.IdempotencyKey))}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ChangeRole(ctx, code, forward, req, bearer)
	}, func(resp *http.Response) error {
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}
