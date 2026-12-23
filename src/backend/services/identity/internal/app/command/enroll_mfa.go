// Package command chứa các use case ghi của identity.
package command

import (
	"context"
	"encoding/base32"
	"errors"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// errEnrollUnauthorized báo tài khoản không tồn tại hoặc không đăng nhập được.
// Cùng Detail với tầng xác thực access token để client không phân biệt được.
var errEnrollUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")

// EnrollMFAOutput là secret và URI otpauth để đăng ký ứng dụng xác thực.
type EnrollMFAOutput struct {
	// Secret là secret TOTP dạng Base32 không đệm, để nhập tay khi không quét được QR.
	Secret string
	// URI là URI otpauth://totp/... để dựng mã QR.
	URI string
}

// EnrollMFA bắt đầu đăng ký MFA: tạo secret nếu chưa có, rồi trả secret hiện có.
type EnrollMFA struct {
	tx       app.Transactor
	accounts app.AccountRepository
	mfa      app.MFARepository
	clock    app.Clock
}

// NewEnrollMFA tạo use case EnrollMFA.
func NewEnrollMFA(tx app.Transactor, accounts app.AccountRepository, mfa app.MFARepository, clock app.Clock) *EnrollMFA {
	return &EnrollMFA{tx: tx, accounts: accounts, mfa: mfa, clock: clock}
}

// Handle khóa dòng tài khoản tới hết transaction, kiểm CanSignIn trên bản vừa khóa,
// rồi thêm credential chưa xác nhận bằng AddIfAbsent và đọc lại bằng ForUpdate trong
// cùng transaction, nên gọi hai lần kể cả song song đều trả cùng một secret.
// Đã xác nhận MFA trả domain.ErrMFAAlreadyEnabled; tài khoản không tồn tại hoặc
// không đăng nhập được trả lỗi unauthorized.
func (e *EnrollMFA) Handle(ctx context.Context, accountID uuid.UUID) (EnrollMFAOutput, error) {
	var out EnrollMFAOutput
	err := e.tx.Do(ctx, func(ctx context.Context) error {
		acc, err := e.accounts.ForUpdate(ctx, accountID)
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
			return errEnrollUnauthorized
		}
		if err != nil {
			return err
		}
		if !acc.CanSignIn() {
			return errEnrollUnauthorized
		}
		now := e.clock.Now()
		cred := domain.NewTOTPCredential(uuid.NewV7(), accountID, domain.NewTOTPSecret(), now)
		if err := e.mfa.AddIfAbsent(ctx, cred); err != nil {
			return err
		}
		stored, err := e.mfa.ForUpdate(ctx, accountID)
		if err != nil {
			return err
		}
		if stored.Confirmed() {
			return domain.ErrMFAAlreadyEnabled
		}
		out = EnrollMFAOutput{
			Secret: base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(stored.Secret()),
			URI:    domain.TOTPURI(stored.Secret(), acc.Email()),
		}
		return nil
	})
	if err != nil {
		return EnrollMFAOutput{}, err
	}
	return out, nil
}
