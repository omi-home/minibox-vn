package domain

import (
	"time"

	"github.com/google/uuid"
)

// Giới hạn của phiên nhân viên.
const (
	// SessionMaxAge là tuổi tối đa tuyệt đối của phiên, tính từ lúc xác thực.
	SessionMaxAge = 8 * time.Hour
	// SessionIdleTimeout là khoảng nghỉ tối đa giữa hai lần làm mới.
	SessionIdleTimeout = 30 * time.Minute
)

// Session là phiên đăng nhập có refresh token xoay vòng.
type Session struct {
	id              uuid.UUID
	accountID       uuid.UUID
	authenticatedAt time.Time
	lastRefreshedAt time.Time
	expiresAt       time.Time
	revokedAt       *time.Time
	createdAt       time.Time
	updatedAt       time.Time
}

// NewSession mở phiên sau khi xác thực bằng mật khẩu lúc now.
func NewSession(id, accountID uuid.UUID, now time.Time) Session {
	return Session{
		id: id, accountID: accountID, authenticatedAt: now, lastRefreshedAt: now,
		expiresAt: now.Add(SessionMaxAge), createdAt: now, updatedAt: now,
	}
}

// RestoreSession dựng lại phiên từ DB.
func RestoreSession(id, accountID uuid.UUID, authenticatedAt, lastRefreshedAt, expiresAt time.Time,
	revokedAt *time.Time, createdAt, updatedAt time.Time) Session {
	return Session{
		id: id, accountID: accountID, authenticatedAt: authenticatedAt, lastRefreshedAt: lastRefreshedAt,
		expiresAt: expiresAt, revokedAt: revokedAt, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Refresh làm mới phiên lúc now. Phiên đã thu hồi, quá hạn tuyệt đối hoặc nghỉ từ đủ
// SessionIdleTimeout trở lên trả ErrSessionExpired và không đổi trạng thái.
func (s *Session) Refresh(now time.Time) error {
	if s.revokedAt != nil || !now.Before(s.expiresAt) || now.Sub(s.lastRefreshedAt) >= SessionIdleTimeout {
		return ErrSessionExpired
	}
	s.lastRefreshedAt = now
	s.updatedAt = now
	return nil
}

// Revoke thu hồi phiên; gọi lại không đổi thời điểm thu hồi đầu tiên.
func (s *Session) Revoke(now time.Time) {
	if s.revokedAt != nil {
		return
	}
	s.revokedAt = &now
	s.updatedAt = now
}

// ID trả khóa chính.
func (s Session) ID() uuid.UUID { return s.id }

// AccountID trả tài khoản sở hữu phiên.
func (s Session) AccountID() uuid.UUID { return s.accountID }

// AuthenticatedAt trả thời điểm xác thực bằng mật khẩu.
func (s Session) AuthenticatedAt() time.Time { return s.authenticatedAt }

// LastRefreshedAt trả thời điểm làm mới gần nhất.
func (s Session) LastRefreshedAt() time.Time { return s.lastRefreshedAt }

// ExpiresAt trả thời điểm hết hạn tuyệt đối.
func (s Session) ExpiresAt() time.Time { return s.expiresAt }

// RevokedAt trả thời điểm thu hồi, nil khi còn hiệu lực.
func (s Session) RevokedAt() *time.Time { return s.revokedAt }

// CreatedAt trả thời điểm tạo.
func (s Session) CreatedAt() time.Time { return s.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (s Session) UpdatedAt() time.Time { return s.updatedAt }
