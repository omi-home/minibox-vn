package domain

import (
	"slices"
	"time"

	"uuid"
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
	methods         []string
	createdAt       time.Time
	updatedAt       time.Time
}

// NewSession mở phiên sau khi xác thực bằng mật khẩu lúc now.
func NewSession(id, accountID uuid.UUID, now time.Time) Session {
	return Session{
		id: id, accountID: accountID, authenticatedAt: now, lastRefreshedAt: now,
		expiresAt: now.Add(SessionMaxAge), methods: []string{"pwd"}, createdAt: now, updatedAt: now,
	}
}

// RestoreSession dựng lại phiên từ DB, không kiểm tra quy tắc.
func RestoreSession(id, accountID uuid.UUID, authenticatedAt, lastRefreshedAt, expiresAt time.Time,
	revokedAt *time.Time, createdAt, updatedAt time.Time, methods []string) Session {
	return Session{
		id: id, accountID: accountID, authenticatedAt: authenticatedAt, lastRefreshedAt: lastRefreshedAt,
		expiresAt: expiresAt, revokedAt: revokedAt, methods: methods, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// alive cho biết phiên còn dùng được tại now: chưa thu hồi, chưa tới hạn tuyệt đối
// và chưa nghỉ từ đủ SessionIdleTimeout trở lên.
func (s Session) alive(now time.Time) bool {
	return s.revokedAt == nil && now.Before(s.expiresAt) && now.Sub(s.lastRefreshedAt) < SessionIdleTimeout
}

// ConfirmMFA ghi nhận xác thực MFA lúc now: thêm "mfa" vào tập phương thức (không lặp
// khi gọi lại) và đặt AuthenticatedAt = now. Phiên đã thu hồi, hết hạn hoặc nhàn rỗi
// từ đủ SessionIdleTimeout trở lên trả ErrSessionExpired và không đổi trạng thái;
// không đổi ExpiresAt và LastRefreshedAt.
func (s *Session) ConfirmMFA(now time.Time) error {
	if !s.alive(now) {
		return ErrSessionExpired
	}
	if !slices.Contains(s.methods, "mfa") {
		s.methods = append(s.methods, "mfa")
	}
	s.authenticatedAt = now
	s.updatedAt = now
	return nil
}

// Refresh làm mới phiên lúc now. Phiên đã thu hồi, quá hạn tuyệt đối hoặc nghỉ từ đủ
// SessionIdleTimeout trở lên trả ErrSessionExpired và không đổi trạng thái.
func (s *Session) Refresh(now time.Time) error {
	if !s.alive(now) {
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

// AuthenticatedAt trả thời điểm xác thực gần nhất (mật khẩu hoặc MFA).
func (s Session) AuthenticatedAt() time.Time { return s.authenticatedAt }

// LastRefreshedAt trả thời điểm làm mới gần nhất.
func (s Session) LastRefreshedAt() time.Time { return s.lastRefreshedAt }

// ExpiresAt trả thời điểm hết hạn tuyệt đối.
func (s Session) ExpiresAt() time.Time { return s.expiresAt }

// RevokedAt trả thời điểm thu hồi, nil khi còn hiệu lực.
func (s Session) RevokedAt() *time.Time { return s.revokedAt }

// Methods trả tập phương thức xác thực của phiên: "pwd" với mật khẩu, "mfa" với
// mã hai lớp. Trả bản sao để không sửa được trạng thái từ bên ngoài.
func (s Session) Methods() []string { return slices.Clone(s.methods) }

// CreatedAt trả thời điểm tạo.
func (s Session) CreatedAt() time.Time { return s.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (s Session) UpdatedAt() time.Time { return s.updatedAt }
