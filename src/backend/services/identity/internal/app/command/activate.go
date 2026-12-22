package command

import (
	"context"
	"errors"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ActivateInput là dữ liệu để kích hoạt tài khoản.
type ActivateInput struct {
	// Token là token kích hoạt dạng gốc lấy từ link.
	Token string
	// Password là mật khẩu mới.
	Password string
}

// Activate đặt mật khẩu cho tài khoản bằng link kích hoạt dùng một lần.
type Activate struct {
	tx       app.Transactor
	accounts app.AccountRepository
	hasher   app.PasswordHasher
	clock    app.Clock
}

// NewActivate tạo use case Activate.
func NewActivate(tx app.Transactor, accounts app.AccountRepository, hasher app.PasswordHasher, clock app.Clock) *Activate {
	return &Activate{tx: tx, accounts: accounts, hasher: hasher, clock: clock}
}

// Handle kiểm tra mật khẩu rồi dùng token và kích hoạt tài khoản trong một transaction.
// Mật khẩu yếu bị từ chối trước khi chạm vào token nên link vẫn dùng lại được.
// Token lạ, đã dùng hoặc hết hạn trả domain.ErrActivationLinkInvalid.
func (a *Activate) Handle(ctx context.Context, in ActivateInput) error {
	if err := domain.CheckPassword(in.Password); err != nil {
		return err
	}
	// Băm ngoài transaction để không giữ khóa dòng token trong lúc Argon2 chạy.
	passwordHash, err := a.hasher.Hash(ctx, in.Password)
	if err != nil {
		return err
	}
	return a.tx.Do(ctx, func(ctx context.Context) error {
		// Lấy khóa tạo chủ shop trước khóa dòng token, cùng thứ tự với CreateOwner: một lần chạy lại
		// CreateOwner không thể đọc chủ shop còn pending rồi cấp link mới sau khi việc kích hoạt commit.
		if err := a.accounts.LockOwnerCreation(ctx); err != nil {
			return err
		}
		tok, err := a.accounts.ActivationForUpdate(ctx, domain.HashSecret(in.Token))
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
			return domain.ErrActivationLinkInvalid
		}
		if err != nil {
			return err
		}
		now := a.clock.Now()
		if err := tok.Use(now); err != nil {
			return err
		}
		acc, err := a.accounts.ByID(ctx, tok.AccountID())
		if err != nil {
			return err
		}
		if err := acc.Activate(passwordHash, now); err != nil {
			return err
		}
		if err := a.accounts.Update(ctx, acc); err != nil {
			return err
		}
		return a.accounts.SaveActivation(ctx, tok)
	})
}
