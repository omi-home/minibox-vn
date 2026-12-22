package domain

import "minibox/pkg/apperr"

// Các lỗi nghiệp vụ của miền identity; mã lỗi là hợp đồng với client.
var (
	// ErrActivationLinkInvalid báo link kích hoạt đã dùng, hết hạn hoặc không dùng được.
	ErrActivationLinkInvalid = apperr.New(apperr.Gone, "activation_link_invalid", "Link kích hoạt không còn hiệu lực.")
	// ErrInvalidCredentials báo thông tin đăng nhập sai; không nói rõ sai phần nào.
	ErrInvalidCredentials = apperr.New(apperr.Unauthorized, "invalid_credentials", "Thông tin đăng nhập không đúng.")
	// ErrSessionExpired báo phiên đã hết hạn, bị thu hồi hoặc refresh token không dùng được.
	ErrSessionExpired = apperr.New(apperr.Unauthorized, "session_expired", "Phiên đăng nhập đã hết hạn.")
	// ErrOwnerExists báo đã có chủ shop nên không tạo thêm được.
	ErrOwnerExists = apperr.New(apperr.Conflict, "owner_exists", "Tài khoản chủ shop đã tồn tại.")
)
