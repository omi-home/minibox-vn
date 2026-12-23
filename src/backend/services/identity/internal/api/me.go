package api

import (
	"context"
	"slices"

	"github.com/oapi-codegen/runtime/types"

	"minibox/pkg/apperr"
	"minibox/pkg/authz"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/command"
)

// GetMe trả hồ sơ của người dùng trong access token, kèm trạng thái MFA, cờ
// phiên đã qua MFA, quyền toàn hệ thống từ token và các phân công vai trò.
func (s *server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	u, ok := currentuser.From(ctx)
	if !ok {
		return nil, apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")
	}
	m, err := s.deps.Me.Handle(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	perms := u.Permissions[authz.Global]
	if perms == nil {
		perms = []string{}
	}
	roles := make([]gen.MeRole, 0, len(m.Roles))
	for _, r := range m.Roles {
		roles = append(roles, gen.MeRole{
			Code: r.RoleCode, Name: r.RoleName,
			Farms: nonNilStrings(r.Farms), Warehouses: nonNilStrings(r.Warehouses),
		})
	}
	return gen.GetMe200JSONResponse{
		Id: types.UUID(m.ID), Email: m.Email, DisplayName: m.DisplayName, Kind: gen.MeKind(m.Kind),
		MfaEnabled:  m.MFAEnabled,
		MfaVerified: slices.Contains(u.AuthenticationMethods, "mfa"),
		Permissions: perms,
		Roles:       roles,
	}, nil
}

// nonNilStrings đổi nil thành danh sách rỗng để hợp đồng luôn trả mảng.
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// ChangePassword đổi mật khẩu của người dùng trong access token.
// Route khai mặc định trong routes nên staff chưa qua MFA bị chặn 403
// mfa_required trước khi tới hàm này, như spec yêu cầu.
func (s *server) ChangePassword(ctx context.Context, req gen.ChangePasswordRequestObject) (gen.ChangePasswordResponseObject, error) {
	u, ok := currentuser.From(ctx)
	if !ok {
		return nil, apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")
	}
	err := s.deps.ChangePassword.Handle(ctx, command.ChangePasswordInput{
		AccountID:    u.ID,
		RefreshToken: req.Body.RefreshToken,
		Current:      req.Body.CurrentPassword,
		New:          req.Body.NewPassword,
	})
	if err != nil {
		return nil, err
	}
	return gen.ChangePassword204Response{}, nil
}
