// Package app chứa use case của identity và các port mà adapter phải cài.
package app

import (
	"context"
	"encoding/hex"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

// AttemptSubject là đối tượng đếm lần thử sai: Key là khóa lưu vào
// attempt_limit, Threshold là số lần sai liên tiếp thì khóa tạm.
type AttemptSubject struct {
	// Key là khóa đối tượng dạng "<loại>:<giá trị>": giá trị là băm cho mật
	// khẩu và địa chỉ, là id tài khoản cho MFA; bảng không chứa email hay IP
	// dạng gốc.
	Key string
	// Threshold là ngưỡng khóa tạm trong cửa sổ một giờ.
	Threshold int
}

// PasswordSubject tạo đối tượng đếm theo định danh đăng nhập đã chuẩn hóa,
// Key là "password:" cộng băm SHA-256 của giá trị.
func PasswordSubject(identifier string) AttemptSubject {
	return AttemptSubject{Key: "password:" + hex.EncodeToString(domain.HashSecret(identifier)), Threshold: domain.AccountThreshold}
}

// AddressSubject tạo đối tượng đếm theo địa chỉ IP, Key là "address:" cộng
// băm SHA-256 của giá trị.
func AddressSubject(ip string) AttemptSubject {
	return AttemptSubject{Key: "address:" + hex.EncodeToString(domain.HashSecret(ip)), Threshold: domain.AddressThreshold}
}

// MFASubject tạo đối tượng đếm theo tài khoản cho mã MFA, Key là
// "mfa:" cộng id tài khoản.
func MFASubject(accountID uuid.UUID) AttemptSubject {
	return AttemptSubject{Key: "mfa:" + accountID.String(), Threshold: domain.AccountThreshold}
}

// AttemptLimiter đếm lần thử sai và khóa tạm. Mọi method chạy trong
// transaction của ctx; Check trả TooManyAttempts kèm RetryAfter khi đối tượng
// còn bị khóa. Reserve đếm trước một lần thử một cách nguyên tử, đồng thời
// chặn tại ngưỡng, để lần thử song song cho cùng một đối tượng vẫn bị giới
// hạn.
type AttemptLimiter interface {
	// Check kiểm tra các đối tượng: còn bị khóa thì trả TooManyAttempts.
	Check(ctx context.Context, now time.Time, subjects ...AttemptSubject) error
	// Reserve đếm trước một lần thử cho đối tượng trong một bước nguyên tử:
	// còn khóa thì trả TooManyAttempts và không đếm, không thì đếm một lần
	// thử và đặt khóa theo ngưỡng, cùng quy tắc như Fail.
	Reserve(ctx context.Context, now time.Time, subject AttemptSubject) error
	// Fail ghi thêm một lần thử sai cho các đối tượng, đặt khóa theo ngưỡng.
	Fail(ctx context.Context, now time.Time, subjects ...AttemptSubject) error
	// Reset xóa bộ đếm của đối tượng.
	Reset(ctx context.Context, subject AttemptSubject) error
}
