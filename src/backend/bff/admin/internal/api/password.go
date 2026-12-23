package api

import (
	"context"
	"net/http"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
)

// ChangePassword đổi mật khẩu của chính người dùng: lấy refresh token từ phiên đã qua
// authorized, gửi kèm bearer, mật khẩu hiện tại và mật khẩu mới tới identity rồi trả 204
// không body. Phiên hiện tại không bị xoay token nên cookie giữ nguyên và còn dùng được;
// lỗi của identity (mật khẩu hiện tại sai, mật khẩu mới không hợp lệ, chưa qua MFA, bị
// giới hạn lần thử) được giữ nguyên mã, body lỗi không lặp lại mật khẩu.
func (s *server) ChangePassword(w http.ResponseWriter, r *http.Request) {
	var body gen.ChangePasswordRequest
	if !decodeBody(w, r, &body) {
		return
	}
	d, ok := s.authorized(w, r)
	if !ok {
		return
	}
	resp, err := s.deps.Identity.ChangePassword(r.Context(), identity.ChangePasswordJSONRequestBody{
		RefreshToken:    d.RefreshToken,
		CurrentPassword: body.CurrentPassword,
		NewPassword:     body.NewPassword,
	}, func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+d.AccessToken)
		return nil
	})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if s.relayMFA(w, r, resp) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
