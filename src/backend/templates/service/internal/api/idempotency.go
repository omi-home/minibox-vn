// Khi chép mẫu: chỉ đổi đường dẫn import; route nào chống trùng thì khai onceStatus trong routes.

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"uuid"

	"minibox/pkg/currentuser"
	"minibox/pkg/idempotency"
	"minibox/templates/service/internal/api/gen"
)

// errNoUser báo route chống trùng chạy mà ctx không có người dùng: lỗi lập trình, thành 500.
var errNoUser = errors.New("idempotent chạy ngoài guard: ctx không có người dùng")

// idempotent chạy các route khai onceStatus đúng một lần cho mỗi khóa của người
// gọi; lần gửi trùng nhận lại mã và nội dung của lần đầu. Middleware này phải
// nằm trong guard: guard kiểm quyền cả với lần gửi trùng và đặt người dùng vào ctx.
func idempotent(store *idempotency.Store) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		status := routes[operationID].onceStatus
		if status == 0 {
			return next
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			req, err := onceRequest(ctx, r, operationID, request)
			if err != nil {
				return nil, err
			}
			var resp any
			body, replayed, err := store.Do(ctx, req, func(ctx context.Context) ([]byte, error) {
				var err error
				if resp, err = next(ctx, w, r, request); err != nil {
					return nil, err
				}
				return json.Marshal(resp)
			})
			if err != nil {
				return nil, err
			}
			if !replayed {
				return resp, nil
			}
			// resp và err đều nil nên strict server không ghi thêm.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return nil, nil
		}
	}
}

// onceRequest nhận dạng yêu cầu bằng người gọi, khóa và băm của thao tác cùng nội dung gửi lên.
func onceRequest(ctx context.Context, r *http.Request, operationID string, request any) (idempotency.Request, error) {
	key, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
	if err != nil {
		return idempotency.Request{}, errInvalidRequest
	}
	content, err := json.Marshal(request)
	if err != nil {
		return idempotency.Request{}, fmt.Errorf("băm yêu cầu %s: %w", operationID, err)
	}
	// idempotency_key của service này không có khóa ngoại tới tài khoản để chặn id
	// rỗng, nên thiếu người dùng phải dừng ở đây, trước khi chạm tới store.
	user, ok := currentuser.From(ctx)
	if !ok {
		return idempotency.Request{}, errNoUser
	}
	return idempotency.Request{
		AccountID: user.ID,
		Key:       key,
		Hash:      sha256.Sum256(append([]byte(operationID+"\x00"), content...)),
	}, nil
}
