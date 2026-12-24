package command

import (
	"context"
	"errors"
	"slices"
	"time"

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

// lockMFAForSession khóa phiên của refresh token, đọc giờ ngay sau khi có
// khóa để phiên hết hạn trong lúc chờ khóa bị từ chối, kiểm phiên còn dùng
// được tại now theo miền trước khi đối chiếu mã, rồi đọc tài khoản của phiên
// (không khóa dòng tài khoản: thao tác quản trị khóa tài khoản trước rồi mới
// thu hồi phiên, nên khóa tài khoản sau phiên ở đây sẽ gây deadlock) và khóa
// credential MFA của tài khoản. Refresh token lạ, đã dùng, phiên hết hạn hoặc
// tài khoản không đăng nhập được trả domain.ErrSessionExpired; chưa có
// credential trả domain.ErrMFANotEnabled. Các lỗi này không tính là lần thử.
// Phiên chỉ đổi trên bản trong bộ nhớ; việc lưu phiên khi mã đúng do người
// gọi quyết định. Trả về phiên, tài khoản, credential, now đã đọc và stepUp
// (true khi phiên đã có "mfa" trước khi nâng).
func lockMFAForSession(ctx context.Context, clock app.Clock, refreshToken string,
	sessions app.SessionRepository, accounts app.AccountRepository, mfa app.MFARepository) (domain.Session, *domain.Account, *domain.TOTPCredential, time.Time, bool, error) {
	s, used, err := lockSession(ctx, sessions, domain.HashSecret(refreshToken))
	if err != nil {
		return domain.Session{}, nil, nil, time.Time{}, false, err
	}
	if used {
		return domain.Session{}, nil, nil, time.Time{}, false, domain.ErrSessionExpired
	}
	// Đọc giờ sau khi có khóa để phiên hết hạn trong lúc chờ bị từ chối.
	now := clock.Now()
	stepUp := slices.Contains(s.Methods(), "mfa")
	// Chỉ đổi bản trong bộ nhớ để hỏi miền về phiên còn dùng được; lưu khi mã đúng.
	if err := s.ConfirmMFA(now); err != nil {
		return domain.Session{}, nil, nil, time.Time{}, false, err
	}
	a, err := accounts.ByID(ctx, s.AccountID())
	if err != nil {
		return domain.Session{}, nil, nil, time.Time{}, false, err
	}
	if !a.CanSignIn() {
		return domain.Session{}, nil, nil, time.Time{}, false, domain.ErrSessionExpired
	}
	cred, err := mfa.ForUpdate(ctx, a.ID())
	if isNotFound(err) {
		return domain.Session{}, nil, nil, time.Time{}, false, domain.ErrMFANotEnabled
	}
	if err != nil {
		return domain.Session{}, nil, nil, time.Time{}, false, err
	}
	return s, a, cred, now, stepUp, nil
}
