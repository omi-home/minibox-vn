// Package apperr định nghĩa lỗi nghiệp vụ mà tầng api ánh xạ sang mã HTTP.
package apperr

// Kind là nhóm lỗi nghiệp vụ.
type Kind int

// Các nhóm lỗi nghiệp vụ.
const (
	// Validation là dữ liệu đầu vào không hợp lệ.
	Validation Kind = iota + 1
	// Unauthorized là chưa xác thực hoặc thông tin xác thực sai.
	Unauthorized
	// Forbidden là đã xác thực nhưng không đủ quyền.
	Forbidden
	// NotFound là không tìm thấy tài nguyên.
	NotFound
	// Conflict là xung đột với trạng thái hiện tại.
	Conflict
	// Gone là tài nguyên đã hết hạn hoặc không còn.
	Gone
	// Unavailable là dịch vụ tạm thời không dùng được.
	Unavailable
)

// Error là lỗi nghiệp vụ có mã ổn định để client xử lý.
type Error struct {
	// Code là mã lỗi ổn định, dạng snake_case.
	Code string
	// Kind là nhóm lỗi.
	Kind Kind
	// Detail là mô tả cho người đọc.
	Detail string
}

// New tạo lỗi nghiệp vụ mới.
func New(kind Kind, code, detail string) *Error {
	return &Error{Code: code, Kind: kind, Detail: detail}
}

// Error trả "code: detail", hoặc chỉ code khi không có detail.
func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}
