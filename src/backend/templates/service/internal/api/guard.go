// Khi chép mẫu: thay các hằng quyền và bảng routes bằng quyền và operation của service mới.

package api

import (
	"context"
	"net/http"

	"minibox/pkg/apperr"
	"minibox/pkg/authn"
	"minibox/pkg/authz"
	"minibox/templates/service/internal/api/gen"
)

const (
	permSampleItemRead   = "sample.item.read"
	permSampleItemManage = "sample.item.manage"
)

// access là điều kiện để gọi một route. Mọi route đều cần token và MFA.
type access struct {
	// permission là mã quyền phải có ở phạm vi toàn hệ thống; để rỗng thì không ai gọi được.
	permission string
	// onceStatus là mã HTTP khi thành công của route chỉ chạy một lần cho mỗi
	// Idempotency-Key; 0 là không chống trùng.
	onceStatus int
}

// routes khai điều kiện của từng operation, theo operation id mà mã sinh truyền
// cho strict middleware (viết hoa chữ đầu). Operation không có ở đây bị chặn.
var routes = map[string]access{
	"ListSampleItems":  {permission: permSampleItemRead},
	"CreateSampleItem": {permission: permSampleItemManage, onceStatus: http.StatusCreated},
}

var errRouteForbidden = apperr.New(apperr.Forbidden, "forbidden", "Không đủ quyền.")

// guard chặn request không đạt điều kiện khai trong routes, theo thứ tự token, MFA, quyền.
func guard(verifier *authn.Verifier) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (resp any, err error) {
			a, ok := routes[operationID]
			if !ok {
				return nil, errRouteForbidden
			}
			// Token sai thì Middleware tự ghi problem; resp và err đều nil nên strict server không ghi thêm.
			verifier.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Ensure kiểm MFA trước rồi mới kiểm quyền.
				if err = authz.Ensure(r.Context(), a.permission, authz.Global); err == nil {
					resp, err = next(r.Context(), w, r, request)
				}
			})).ServeHTTP(w, r.WithContext(ctx))
			return resp, err
		}
	}
}
