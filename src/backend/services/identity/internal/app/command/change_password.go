// Package command chứa use case ghi của identity.
package command

import (
	"context"
	"fmt"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ErrCurrentPasswordInvalid báo mật khẩu hiện tại không đúng.
var ErrCurrentPasswordInvalid = apperr.New(apperr.Validation, "current_password_invalid", "Mật khẩu hiện tại không đúng.")

// ChangePasswordInput là dữ liệu để đổi mật khẩu của chính người dùng.
type ChangePasswordInput struct {
	// AccountID là id tài khoản của người thực hiện.
	AccountID uuid.UUID
	// RefreshToken là refresh token dạng gốc của phiên hiện tại, phiên này không bị thu hồi.
	RefreshToken string
	// Current là mật khẩu hiện tại dạng gốc.
	Current string
	// New là mật khẩu mới dạng gốc.
	New string
}

// ChangePassword đổi mật khẩu của chính người dùng và thu hồi mọi phiên khác.
type ChangePassword struct {
	tx       app.Transactor
	accounts app.AccountRepository
	sessions app.SessionRepository
	hasher   app.PasswordHasher
	limiter  app.AttemptLimiter
	auditor  app.Auditor
	clock    app.Clock
}

// NewChangePassword tạo use case ChangePassword.
func NewChangePassword(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	hasher app.PasswordHasher, limiter app.AttemptLimiter, auditor app.Auditor, clock app.Clock) *ChangePassword {
	return &ChangePassword{tx: tx, accounts: accounts, sessions: sessions, hasher: hasher,
		limiter: limiter, auditor: auditor, clock: clock}
}

// Handle kiểm tra mật khẩu hiện tại rồi đổi sang mật khẩu mới trong một transaction ghi nhận.
//
// Mật khẩu mới yếu trả lỗi của domain.CheckPassword trước. Refresh token lạ,
// đã dùng, phiên hết hạn hoặc nhàn rỗi, phiên của tài khoản khác và tài khoản không đăng nhập
// được trả domain.ErrSessionExpired trước khi Reserve và so mật khẩu. Mật khẩu hiện tại sai trả
// ErrCurrentPasswordInvalid và được đếm vào bộ đếm mật khẩu dùng chung với đăng nhập
// (app.PasswordSubject của email đã chuẩn hóa của tài khoản); mật khẩu đúng thì bộ đếm được Reset.
//
// Băm mật khẩu mới và so mật khẩu hiện tại chạy ngoài transaction để không giữ kết nối DB
// trong lúc Argon2 chạy; Reserve chạy trước khi so mật khẩu. Hash được đổi bằng khóa lạc quan
// (accounts.Update theo version): vẫn phải đọc lại đúng hash đã kiểm trong transaction ghi nhận.
// Lưu tài khoản trước rồi mới RevokeAll mọi phiên khác, để lượt đăng nhập hay đăng ký MFA
// chạy song song không bỏ sót phiên nào. Ghi password_changed cùng transaction; nhật ký không
// chứa mật khẩu.
func (c *ChangePassword) Handle(ctx context.Context, in ChangePasswordInput) error {
	if err := domain.CheckPassword(in.New); err != nil {
		return err
	}

	var (
		currentHash string
		sessionID   uuid.UUID
		accountID   uuid.UUID
	)
	err := c.tx.Do(ctx, func(ctx context.Context) error {
		s, used, err := lockSession(ctx, c.sessions, domain.HashSecret(in.RefreshToken))
		if err != nil {
			return err
		}
		if used {
			return domain.ErrSessionExpired
		}
		now := c.clock.Now()
		// Chỉ đổi bản trong bộ nhớ để hỏi miền về phiên còn dùng được; không lưu lại.
		if err := s.Refresh(now); err != nil {
			return err
		}
		if s.AccountID() != in.AccountID {
			return domain.ErrSessionExpired
		}
		a, err := c.accounts.ByID(ctx, s.AccountID())
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			return domain.ErrSessionExpired
		}
		if err := c.limiter.Reserve(ctx, now, app.PasswordSubject(a.EmailNormalized())); err != nil {
			return err
		}
		currentHash = a.PasswordHash()
		sessionID = s.ID()
		accountID = a.ID()
		return nil
	})
	if err != nil {
		return err
	}

	ok, _, err := c.hasher.Verify(ctx, currentHash, in.Current)
	if err != nil {
		return fmt.Errorf("change password: kiểm tra mật khẩu hiện tại: %w", err)
	}
	if !ok {
		return ErrCurrentPasswordInvalid
	}

	newHash, err := c.hasher.Hash(ctx, in.New)
	if err != nil {
		return fmt.Errorf("change password: băm mật khẩu mới: %w", err)
	}

	return c.tx.Do(ctx, func(ctx context.Context) error {
		now := c.clock.Now()
		a, err := c.accounts.ByID(ctx, accountID)
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			return domain.ErrSessionExpired
		}
		if a.PasswordHash() != currentHash {
			// Mật khẩu đã đổi ở nơi khác trong lúc băm: không ghi đè, coi như sai mật khẩu hiện tại.
			return ErrCurrentPasswordInvalid
		}
		a.SetPasswordHash(newHash, now)
		// Lưu tài khoản trước rồi mới thu hồi phiên để không phiên nào chạy song song sót lại.
		if err := c.accounts.Update(ctx, a); err != nil {
			return err
		}
		if err := c.limiter.Reset(ctx, app.PasswordSubject(a.EmailNormalized())); err != nil {
			return err
		}
		except := sessionID
		if err := c.sessions.RevokeAll(ctx, accountID, &except, now); err != nil {
			return err
		}
		self := audit.Party{Kind: "account", ID: a.ID(), Name: a.DisplayName()}
		return c.auditor.Write(ctx, audit.Entry{Action: app.ActionPasswordChanged, Actor: &self, Target: self})
	})
}
