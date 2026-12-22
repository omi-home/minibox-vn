package command

import (
	"context"
	"errors"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// lockSession khóa phiên của token, đổi NotFound thành domain.ErrSessionExpired.
func lockSession(ctx context.Context, sessions app.SessionRepository, hash []byte) (domain.Session, bool, error) {
	s, used, err := sessions.ForUpdate(ctx, hash)
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
		return domain.Session{}, false, domain.ErrSessionExpired
	}
	return s, used, err
}
