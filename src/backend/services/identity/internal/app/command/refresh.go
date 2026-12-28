// Package command chứa các use case ghi của identity.
package command

import (
	"context"

	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// Refresh đổi refresh token lấy cặp token mới và phát hiện token bị dùng lại.
type Refresh struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	sessions    app.SessionRepository
	issuer      app.TokenIssuer
	clock       app.Clock
	assignments app.AssignmentRepository
}

// NewRefresh tạo use case làm mới phiên.
func NewRefresh(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	issuer app.TokenIssuer, clock app.Clock, assignments app.AssignmentRepository) *Refresh {
	return &Refresh{tx: tx, accounts: accounts, sessions: sessions, issuer: issuer, clock: clock, assignments: assignments}
}

// Handle làm mới phiên của refreshToken: token cũ hết dùng, phiên giữ nguyên hạn tuyệt đối.
// Quyền trong access token được đọc lại mỗi lần, nên đổi phân công có hiệu lực mà không phải đăng nhập lại.
// Token lạ hoặc phiên hết hạn trả domain.ErrSessionExpired.
// Token đã dùng, hoặc tài khoản không còn đăng nhập được, thì cả phiên bị thu hồi;
// việc thu hồi được commit rồi mới trả domain.ErrSessionExpired.
func (r *Refresh) Handle(ctx context.Context, refreshToken string) (app.Tokens, error) {
	oldHash := domain.HashSecret(refreshToken)
	var out app.Tokens
	revoked := false
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		now := r.clock.Now()
		s, used, err := lockSession(ctx, r.sessions, oldHash)
		if err != nil {
			return err
		}
		if used {
			revoked = true
			s.Revoke(now)
			return r.sessions.Save(ctx, s)
		}
		a, err := r.accounts.ByID(ctx, s.AccountID())
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			revoked = true
			s.Revoke(now)
			return r.sessions.Save(ctx, s)
		}
		if err := s.Refresh(now); err != nil {
			return err
		}
		plain, newHash := domain.NewSecret()
		if err := r.sessions.Rotate(ctx, s, oldHash, newHash); err != nil {
			return err
		}
		out, err = issueTokens(ctx, r.issuer, r.assignments, a, s, plain)
		return err
	})
	if err != nil {
		return app.Tokens{}, err
	}
	if revoked {
		return app.Tokens{}, domain.ErrSessionExpired
	}
	return out, nil
}
