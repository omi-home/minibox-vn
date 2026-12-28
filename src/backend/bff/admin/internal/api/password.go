package api

import (
	"context"
	"net/http"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
)

// ChangePassword đổi mật khẩu của chính người dùng: gửi refresh token và bearer của phiên kèm
// mật khẩu hiện tại và mật khẩu mới tới identity qua forwardToken rồi trả 204 không body.
// Identity không xoay token của phiên hiện tại nên cookie giữ nguyên, trừ khi tab khác vừa làm mới
// phiên thì cookie chuyển sang phiên mới đó; lỗi của identity (mật khẩu hiện tại sai, mật khẩu mới
// không hợp lệ, chưa qua MFA, bị giới hạn lần thử) được giữ nguyên mã, body lỗi không lặp lại mật khẩu.
func (s *server) ChangePassword(w http.ResponseWriter, r *http.Request) {
	var body gen.ChangePasswordRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if !s.forwardToken(w, r, func(ctx context.Context, d session.Data) (*http.Response, error) {
		return s.deps.Identity.ChangePassword(ctx, identity.ChangePasswordJSONRequestBody{
			RefreshToken:    d.RefreshToken,
			CurrentPassword: body.CurrentPassword,
			NewPassword:     body.NewPassword,
		}, func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+d.AccessToken)
			return nil
		})
	}, nil) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
