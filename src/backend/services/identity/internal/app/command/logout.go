package command

import (
	"context"
	"errors"

	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// Logout thu hồi phiên của một refresh token.
type Logout struct {
	tx       app.Transactor
	sessions app.SessionRepository
	clock    app.Clock
}

// NewLogout tạo use case đăng xuất.
func NewLogout(tx app.Transactor, sessions app.SessionRepository, clock app.Clock) *Logout {
	return &Logout{tx: tx, sessions: sessions, clock: clock}
}

// Handle thu hồi phiên chứa refreshToken. Token lạ, đã dùng hoặc phiên đã thu hồi đều không lỗi.
func (l *Logout) Handle(ctx context.Context, refreshToken string) error {
	return l.tx.Do(ctx, func(ctx context.Context) error {
		s, _, err := lockSession(ctx, l.sessions, domain.HashSecret(refreshToken))
		if errors.Is(err, domain.ErrSessionExpired) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.RevokedAt() != nil {
			return nil
		}
		s.Revoke(l.clock.Now())
		return l.sessions.Save(ctx, s)
	})
}
