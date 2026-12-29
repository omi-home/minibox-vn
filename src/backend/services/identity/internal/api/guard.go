package api

import (
	"context"
	"net/http"
	"time"

	"minibox/pkg/apperr"
	"minibox/pkg/authn"
	"minibox/pkg/authz"
	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/domain"
)

// access là điều kiện để gọi một route. Giá trị rỗng nghĩa là cần token và MFA.
type access struct {
	// public là route không kiểm access token.
	public bool
	// preMFA là route nhận cả phiên của nhân viên chưa qua MFA.
	preMFA bool
	// permission là mã quyền phải có ở phạm vi toàn hệ thống; rỗng là không đòi quyền.
	permission string
	// extraPermission trả mã quyền đòi thêm theo nội dung request, cũng ở phạm vi
	// toàn hệ thống; rỗng là không đòi thêm. nil là route không có quyền theo nội dung.
	extraPermission func(request any) string
	// stepUp là route đòi lần xác thực MFA gần nhất còn mới.
	stepUp bool
	// once là route chỉ chạy một lần cho mỗi Idempotency-Key; nil là không chống trùng.
	once *once
}

// routes khai điều kiện của từng operation, theo operation id mà mã sinh truyền
// cho strict middleware (viết hoa chữ đầu). Operation không có ở đây bị chặn.
var routes = map[string]access{
	"Activate":          {public: true},
	"Login":             {public: true},
	"Refresh":           {public: true},
	"Logout":            {public: true},
	"EnrollMfa":         {preMFA: true},
	"ConfirmMfa":        {public: true},
	"VerifyMfa":         {public: true},
	"GetMe":             {preMFA: true},
	"ChangePassword":    {},
	"ListStaff":         {permission: domain.PermStaffRead},
	"GetStaff":          {permission: domain.PermStaffRead},
	"CreateStaff":       {permission: domain.PermStaffManage, extraPermission: createStaffExtraPermission, stepUp: true, once: &once{status: http.StatusCreated, withhold: true}},
	"ChangeAssignments": {permission: domain.PermAssignmentManage, stepUp: true, once: &once{status: http.StatusNoContent}},
	"LockStaff":         {permission: domain.PermStaffManage, stepUp: true, once: &once{status: http.StatusNoContent}},
	"UnlockStaff":       {permission: domain.PermStaffManage, stepUp: true, once: &once{status: http.StatusNoContent}},
	"ResetStaff":        {permission: domain.PermStaffManage, stepUp: true, once: &once{status: http.StatusOK, withhold: true}},
	"ListRoles":         {permission: domain.PermRoleRead},
	"GetRole":           {permission: domain.PermRoleRead},
	"ChangeRole":        {permission: domain.PermRoleManage, stepUp: true, once: &once{status: http.StatusNoContent}},
	"ListAudit":         {permission: domain.PermAuditRead},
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

var errRouteForbidden = apperr.New(apperr.Forbidden, "forbidden", "Không đủ quyền.")

// guard chặn request không đạt điều kiện khai trong routes, theo thứ tự
// token, MFA, quyền (kể cả quyền theo nội dung request), step-up.
func guard(verifier *authn.Verifier, now func() time.Time) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (resp any, err error) {
			a, ok := routes[operationID]
			if !ok {
				return nil, errRouteForbidden
			}
			if a.public {
				return next(ctx, w, r, request)
			}
			// Token sai thì Middleware tự ghi problem; resp và err đều nil nên strict server không ghi thêm.
			verifier.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err = a.check(r.Context(), now(), request); err == nil {
					resp, err = next(r.Context(), w, r, request)
				}
			})).ServeHTTP(w, r.WithContext(ctx))
			return resp, err
		}
	}
}

// check kiểm người dùng trong ctx đạt MFA, quyền, quyền theo nội dung request rồi step-up.
func (a access) check(ctx context.Context, now time.Time, request any) error {
	if !a.preMFA {
		if err := authz.MFA(ctx); err != nil {
			return err
		}
	}
	if a.permission != "" {
		if err := authz.Ensure(ctx, a.permission, authz.Global); err != nil {
			return err
		}
	}
	if a.extraPermission != nil {
		if p := a.extraPermission(request); p != "" {
			if err := authz.Ensure(ctx, p, authz.Global); err != nil {
				return err
			}
		}
	}
	if a.stepUp {
		return authz.RecentMFA(ctx, now, authz.StepUpMaxAge)
	}
	return nil
}
