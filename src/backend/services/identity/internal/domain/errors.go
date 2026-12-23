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
	// ErrMFACodeInvalid báo mã TOTP sai, lệch quá một bước hoặc đã dùng rồi.
	ErrMFACodeInvalid = apperr.New(apperr.Validation, "mfa_code_invalid", "Mã xác thực không đúng.")
	// ErrMFAAlreadyEnabled báo tài khoản đã xác nhận đăng ký MFA.
	ErrMFAAlreadyEnabled = apperr.New(apperr.Conflict, "mfa_already_enabled", "Xác thực hai lớp đã được bật.")
	// ErrMFANotEnabled báo tài khoản chưa xác nhận đăng ký MFA nên chưa xác minh được.
	ErrMFANotEnabled = apperr.New(apperr.Conflict, "mfa_not_enabled", "Xác thực hai lớp chưa được bật.")
	// ErrRoleImmutable báo vai trò Chủ shop luôn có mọi quyền và không sửa được.
	ErrRoleImmutable = apperr.New(apperr.Conflict, "role_immutable", "Vai trò Chủ shop không sửa được.")
	// ErrPermissionUnknown báo mã quyền ngoài danh mục.
	ErrPermissionUnknown = apperr.New(apperr.Validation, "permission_unknown", "Mã quyền không có trong danh mục.")
	// ErrPrivilegeExceeded báo người thực hiện không có quyền bằng quyền được cấp.
	ErrPrivilegeExceeded = apperr.New(apperr.Forbidden, "privilege_exceeded", "Bạn không có đủ quyền để thực hiện thao tác này.")
	// ErrAssignmentInvalid báo phân công trùng vai trò, mã phạm vi không hợp
	// lệ, quá số mã phạm vi, hoặc Chủ shop bị giới hạn phạm vi.
	ErrAssignmentInvalid = apperr.New(apperr.Validation, "assignment_invalid", "Phân công vai trò không hợp lệ.")
	// ErrLastOwner báo không được khóa hoặc gỡ quyền của chủ shop cuối cùng
	// còn hoạt động.
	ErrLastOwner = apperr.New(apperr.Conflict, "last_owner", "Không thể bỏ chủ shop cuối cùng còn hoạt động.")
	// ErrTooManyAttempts báo đã thử sai quá nhiều lần; xem RetryAfter của
	// TooManyAttempts để biết thời gian chờ trước khi thử lại.
	ErrTooManyAttempts = apperr.New(apperr.TooManyRequests, "too_many_attempts", "Thử quá nhiều lần, vui lòng thử lại sau.")
	// ErrAccountState báo trạng thái tài khoản không cho phép thao tác khóa,
	// mở khóa hoặc đặt lại quyền truy cập.
	ErrAccountState = apperr.New(apperr.Conflict, "account_state_invalid", "Trạng thái tài khoản không hợp lệ.")
)
