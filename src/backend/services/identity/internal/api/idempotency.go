package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	"uuid"

	"minibox/pkg/currentuser"
	"minibox/pkg/idempotency"
	"minibox/services/identity/internal/api/gen"
)

// once là cách trả lời lần gửi trùng của một route chỉ được chạy một lần cho
// mỗi Idempotency-Key.
type once struct {
	// status là mã HTTP khi thành công, dùng lại cho lần gửi trùng.
	status int
	// withhold là kết quả có link kích hoạt: không lưu, lần gửi trùng nhận
	// 409 idempotency_result_withheld.
	withhold bool
}

// idempotent chạy các route khai once đúng một lần cho mỗi khóa của người
// gọi. Middleware này phải nằm trong guard: guard kiểm quyền cả với lần gửi
// trùng và đặt người dùng vào ctx.
func idempotent(store *idempotency.Store) gen.StrictMiddlewareFunc {
	return func(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		o := routes[operationID].once
		if o == nil {
			return next
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			req, err := o.request(ctx, r, operationID, request)
			if err != nil {
				return nil, err
			}
			var resp any
			body, replayed, err := store.Do(ctx, req, func(ctx context.Context) ([]byte, error) {
				var err error
				if resp, err = next(ctx, w, r, request); err != nil {
					return nil, err
				}
				return o.body(resp)
			})
			if err != nil {
				return nil, err
			}
			if !replayed {
				return resp, nil
			}
			// resp và err đều nil nên strict server không ghi thêm.
			if body != nil {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(o.status)
			_, _ = w.Write(body)
			return nil, nil
		}
	}
}

// request nhận dạng yêu cầu bằng người gọi, khóa và băm của thao tác cùng nội dung gửi lên.
func (o *once) request(ctx context.Context, r *http.Request, operationID string, request any) (idempotency.Request, error) {
	key, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
	if err != nil {
		return idempotency.Request{}, errInvalidRequest
	}
	content, err := json.Marshal(request)
	if err != nil {
		return idempotency.Request{}, fmt.Errorf("băm yêu cầu %s: %w", operationID, err)
	}
	// Thiếu người dùng thì id rỗng bị khóa ngoại của idempotency_key từ chối.
	user, _ := currentuser.From(ctx)
	return idempotency.Request{
		AccountID: user.ID,
		Key:       key,
		Hash:      sha256.Sum256(append([]byte(operationID+"\x00"), content...)),
		Withhold:  o.withhold,
	}, nil
}

// body trả nội dung của lần đầu; nil khi response không có nội dung. Store tự bỏ nội dung khi withhold.
func (o *once) body(resp any) ([]byte, error) {
	if o.status == http.StatusNoContent {
		return nil, nil
	}
	return json.Marshal(resp)
}
