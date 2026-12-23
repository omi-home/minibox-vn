package domain

import (
	"time"

	"minibox/pkg/apperr"
)

// AttemptWindow là cửa sổ đếm lần thử sai: lần sai cuối cách quá khoảng này
// thì bộ đếm bắt đầu lại từ 1.
const AttemptWindow = time.Hour

// AccountThreshold là số lần sai liên tiếp trong cửa sổ cho theo tài khoản
// thì tài khoản bị khóa tạm.
const AccountThreshold = 5

// AddressThreshold là số lần sai liên tiếp trong cửa sổ cho theo địa chỉ
// (IP) thì địa chỉ bị khóa tạm.
const AddressThreshold = 50

// Thời gian khóa khởi điểm và trần theo quy tắc khóa tạm.
const (
	lockBase = time.Minute
	lockMax  = 15 * time.Minute
)

// LockDuration là thời gian khóa tạm còn phải chờ khi đã có failures lần sai
// liên tiếp trong cửa sổ với ngưỡng threshold: chưa đạt ngưỡng thì 0, đạt
// ngưỡng thì 1 phút, mỗi lần sai thêm gấp đôi, trần 15 phút. Ngưỡng không
// dương thì không khóa.
func LockDuration(failures, threshold int) time.Duration {
	if threshold <= 0 || failures < threshold {
		return 0
	}
	// failures - threshold lần sai vượt ngưỡng = số lần gấp đôi; dừng ngay
	// khi chạm trần để số lần sai lớn không làm tràn số.
	d := lockBase
	for i := 0; i < failures-threshold && d < lockMax; i++ {
		d *= 2
	}
	if d > lockMax {
		return lockMax
	}
	return d
}

// TooManyAttempts tạo lỗi quá nhiều lần thử với thời gian chờ wait; mã
// too_many_attempts để tầng api trả 429 kèm Retry-After.
func TooManyAttempts(wait time.Duration) error {
	return &apperr.Error{
		Code:       ErrTooManyAttempts.Code,
		Kind:       ErrTooManyAttempts.Kind,
		Detail:     ErrTooManyAttempts.Detail,
		RetryAfter: wait,
	}
}
