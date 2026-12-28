package domain

import (
	"time"

	"uuid"
)

// TOTPCredential là thông tin TOTP của một tài khoản, mỗi tài khoản tối đa một;
// secret là dạng gốc trong miền, tầng store mã hóa trước khi lưu.
type TOTPCredential struct {
	id           uuid.UUID
	accountID    uuid.UUID
	secret       []byte
	confirmedAt  *time.Time
	lastUsedStep *int64
	createdAt    time.Time
	updatedAt    time.Time
}

// NewTOTPCredential tạo thông tin TOTP chưa xác nhận cho tài khoản.
func NewTOTPCredential(id, accountID uuid.UUID, secret []byte, now time.Time) *TOTPCredential {
	return &TOTPCredential{
		id: id, accountID: accountID, secret: secret,
		createdAt: now, updatedAt: now,
	}
}

// RestoreTOTPCredential dựng lại thông tin TOTP từ DB, không kiểm tra quy tắc.
// secret là bản gốc đã giải mã ở tầng store.
func RestoreTOTPCredential(id, accountID uuid.UUID, secret []byte, confirmedAt *time.Time,
	lastUsedStep *int64, createdAt, updatedAt time.Time) *TOTPCredential {
	return &TOTPCredential{
		id: id, accountID: accountID, secret: secret, confirmedAt: confirmedAt,
		lastUsedStep: lastUsedStep, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Confirm xác nhận đăng ký MFA bằng mã TOTP: mã đúng thì ghi bước đã dùng và
// đánh dấu đã xác nhận; đã xác nhận rồi trả ErrMFAAlreadyEnabled, mã sai trả
// ErrMFACodeInvalid và không đổi trạng thái.
func (c *TOTPCredential) Confirm(code string, now time.Time) error {
	if c.Confirmed() {
		return ErrMFAAlreadyEnabled
	}
	mark, err := c.match(code, now)
	if err != nil {
		return err
	}
	c.confirmedAt = &now
	c.lastUsedStep = &mark
	c.updatedAt = now
	return nil
}

// Verify xác minh mã TOTP khi đăng nhập hoặc xác thực lại: chưa xác nhận trả
// ErrMFANotEnabled; mã đúng thì ghi bước đã dùng để mỗi mã chỉ dùng một lần,
// mã sai trả ErrMFACodeInvalid và không đổi trạng thái.
func (c *TOTPCredential) Verify(code string, now time.Time) error {
	if !c.Confirmed() {
		return ErrMFANotEnabled
	}
	mark, err := c.match(code, now)
	if err != nil {
		return err
	}
	c.lastUsedStep = &mark
	c.updatedAt = now
	return nil
}

// match tìm bước mà code khớp qua MatchTOTP; không khớp trả ErrMFACodeInvalid.
func (c *TOTPCredential) match(code string, now time.Time) (int64, error) {
	step, ok := MatchTOTP(c.secret, code, now, c.lastUsedStep)
	if !ok {
		return 0, ErrMFACodeInvalid
	}
	return step, nil
}

// Confirmed cho biết tài khoản đã xác nhận đăng ký MFA.
func (c *TOTPCredential) Confirmed() bool { return c.confirmedAt != nil }

// ID trả khóa chính.
func (c *TOTPCredential) ID() uuid.UUID { return c.id }

// AccountID trả tài khoản sở hữu thông tin TOTP.
func (c *TOTPCredential) AccountID() uuid.UUID { return c.accountID }

// Secret trả secret TOTP dạng gốc; tầng store dùng để mã hóa khi lưu, tầng app
// dùng để hiện lúc đăng ký. Không bao giờ ghi vào log hay nhật ký.
func (c *TOTPCredential) Secret() []byte { return c.secret }

// ConfirmedAt trả thời điểm xác nhận đăng ký, nil khi chưa xác nhận.
func (c *TOTPCredential) ConfirmedAt() *time.Time { return c.confirmedAt }

// LastUsedStep trả bước thời gian của mã dùng gần nhất, nil khi chưa dùng.
func (c *TOTPCredential) LastUsedStep() *int64 { return c.lastUsedStep }

// CreatedAt trả thời điểm tạo.
func (c *TOTPCredential) CreatedAt() time.Time { return c.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (c *TOTPCredential) UpdatedAt() time.Time { return c.updatedAt }
