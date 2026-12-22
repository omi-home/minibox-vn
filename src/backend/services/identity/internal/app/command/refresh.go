// Package command chứa các use case ghi của identity.
package command

import (
	"context"
	"errors"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// Refresh đổi refresh token lấy cặp token mới và phát hiện token bị dùng lại.
type Refresh struct {
	tx       app.Transactor
	accounts app.AccountRepository
	sessions app.SessionRepository
	issuer   app.TokenIssuer
	clock    app.Clock
}

// NewRefresh tạo use case làm mới phiên.
func NewRefresh(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	issuer app.TokenIssuer, clock app.Clock) *Refresh {
	return &Refresh{tx: tx, accounts: accounts, sessions: sessions, issuer: issuer, clock: clock}
}

// Handle làm mới phiên của refreshToken: token cũ hết dùng, phiên giữ nguyên hạn tuyệt đối.
// Token lạ, phiên hết hạn hoặc tài khoản không còn đăng nhập được trả domain.ErrSessionExpired.
// Token đã dùng thì cả phiên bị thu hồi; việc thu hồi được commit rồi mới trả lỗi.
func (r *Refresh) Handle(ctx context.Context, refreshToken string) (app.Tokens, error) {
	oldHash := domain.HashSecret(refreshToken)
	var out app.Tokens
	reused := false
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		now := r.clock.Now()
		if _, _, err := lockSession(ctx, r.sessions, oldHash); err != nil {
			return err
		}
		// Đọc lại sau khi đã giữ khóa: ForUpdate chỉ khóa phiên, nên lần đọc phải chờ khóa có thể
		// thấy used cũ của token vừa được giao dịch khác đổi. Câu lệnh mới lấy snapshot mới.
		s, used, err := lockSession(ctx, r.sessions, oldHash)
		if err != nil {
			return err
		}
		if used {
			reused = true
			s.Revoke(now)
			return r.sessions.Save(ctx, s)
		}
		if err := s.Refresh(now); err != nil {
			return err
		}
		a, err := r.accounts.ByID(ctx, s.AccountID())
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			return domain.ErrSessionExpired
		}
		plain, newHash := domain.NewSecret()
		if err := r.sessions.Rotate(ctx, s, oldHash, newHash); err != nil {
			return err
		}
		access, accessExp, err := r.issuer.Issue(*a, s.AuthenticatedAt())
		if err != nil {
			return err
		}
		out = app.Tokens{AccessToken: access, AccessTokenExpiresAt: accessExp, RefreshToken: plain, SessionExpiresAt: s.ExpiresAt()}
		return nil
	})
	if err != nil {
		return app.Tokens{}, err
	}
	if reused {
		return app.Tokens{}, domain.ErrSessionExpired
	}
	return out, nil
}

// lockSession khóa phiên của token, đổi NotFound thành domain.ErrSessionExpired.
func lockSession(ctx context.Context, sessions app.SessionRepository, hash []byte) (domain.Session, bool, error) {
	s, used, err := sessions.ForUpdate(ctx, hash)
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
		return domain.Session{}, false, domain.ErrSessionExpired
	}
	return s, used, err
}
