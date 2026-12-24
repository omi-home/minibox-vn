// Package apperr định nghĩa lỗi nghiệp vụ mà tầng api ánh xạ sang mã HTTP.
package apperr

import "time"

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
	// StepUpRequired là phiên cần xác thực lại gần đây trước khi làm thao tác này.
	StepUpRequired
	// TooManyRequests là đã thử quá nhiều lần; xem RetryAfter để biết thời gian chờ.
	TooManyRequests
)

// Error là lỗi nghiệp vụ có mã ổn định để client xử lý.
type Error struct {
	// Code là mã lỗi ổn định, dạng snake_case.
	Code string
	// Kind là nhóm lỗi.
	Kind Kind
	// Detail là mô tả cho người đọc.
	Detail string
	// RetryAfter là thời gian chờ trước khi thử lại; 0 nghĩa là không có gợi ý.
	RetryAfter time.Duration
}

// New tạo lỗi nghiệp vụ mới.
func New(kind Kind, code, detail string) *Error {
	return &Error{Code: code, Kind: kind, Detail: detail}
}

// Is cho biết lỗi có cùng mã với target không; so theo Code để các bản sao
// của cùng một lỗi nghiệp vụ (khác RetryAfter hay Detail) vẫn match nhau qua
// errors.Is.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return e.Code == t.Code
}

// Error trả "code: detail", hoặc chỉ code khi không có detail.
func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}
