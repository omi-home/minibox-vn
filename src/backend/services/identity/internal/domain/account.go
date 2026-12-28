package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"

	"uuid"
)

// ActivationTTL là thời hạn của link kích hoạt.
const ActivationTTL = 24 * time.Hour

// AccountKind là loại tài khoản.
type AccountKind string

// Các loại tài khoản.
const (
	// KindCustomer là tài khoản khách hàng.
	KindCustomer AccountKind = "customer"
	// KindStaff là tài khoản nhân viên.
	KindStaff AccountKind = "staff"
)

// AccountStatus là trạng thái tài khoản.
type AccountStatus string

// Các trạng thái tài khoản.
const (
	// StatusPending là chưa kích hoạt.
	StatusPending AccountStatus = "pending"
	// StatusActive là đang hoạt động.
	StatusActive AccountStatus = "active"
	// StatusLocked là bị khóa.
	StatusLocked AccountStatus = "locked"
)

// Account là tài khoản đăng nhập.
type Account struct {
	id           uuid.UUID
	kind         AccountKind
	email        string
	emailNorm    string
	username     *string
	displayName  string
	passwordHash string
	status       AccountStatus
	version      int
	createdAt    time.Time
	updatedAt    time.Time
}

// NewAccount tạo tài khoản mới ở trạng thái pending, chưa có mật khẩu.
func NewAccount(id uuid.UUID, kind AccountKind, email, emailNormalized, displayName string, now time.Time) *Account {
	return &Account{
		id: id, kind: kind, email: email, emailNorm: emailNormalized, displayName: displayName,
		status: StatusPending, version: 1, createdAt: now, updatedAt: now,
	}
}

// RestoreAccount dựng lại tài khoản từ DB, không kiểm tra quy tắc.
func RestoreAccount(id uuid.UUID, kind AccountKind, email, emailNormalized string, username *string,
	displayName, passwordHash string, status AccountStatus, version int, createdAt, updatedAt time.Time) *Account {
	return &Account{
		id: id, kind: kind, email: email, emailNorm: emailNormalized, username: username,
		displayName: displayName, passwordHash: passwordHash, status: status, version: version,
		createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Activate đặt mật khẩu và chuyển tài khoản pending sang active.
// Tài khoản không ở trạng thái pending trả ErrActivationLinkInvalid.
func (a *Account) Activate(passwordHash string, now time.Time) error {
	if a.status != StatusPending {
		return ErrActivationLinkInvalid
	}
	a.passwordHash = passwordHash
	a.status = StatusActive
	a.updatedAt = now
	return nil
}

// Lock khóa tài khoản active hoặc pending; tài khoản đã locked trả
// ErrAccountState và không đổi trạng thái.
func (a *Account) Lock(now time.Time) error {
	if a.status == StatusLocked {
		return ErrAccountState
	}
	a.status = StatusLocked
	a.updatedAt = now
	return nil
}

// Unlock mở khóa tài khoản đã locked: có mật khẩu thì về active, chưa có
// mật khẩu thì về pending. Tài khoản không locked trả ErrAccountState và
// không đổi trạng thái.
func (a *Account) Unlock(now time.Time) error {
	if a.status != StatusLocked {
		return ErrAccountState
	}
	if a.passwordHash != "" {
		a.status = StatusActive
	} else {
		a.status = StatusPending
	}
	a.updatedAt = now
	return nil
}

// ResetAccess đặt lại quyền truy cập từ active hoặc pending: xóa mật khẩu
// và về pending. Tài khoản locked trả ErrAccountState và không đổi trạng thái
// hay mật khẩu.
func (a *Account) ResetAccess(now time.Time) error {
	if a.status == StatusLocked {
		return ErrAccountState
	}
	a.passwordHash = ""
	a.status = StatusPending
	a.updatedAt = now
	return nil
}

// CanSignIn cho biết tài khoản được đăng nhập: đang active và đã có mật khẩu.
func (a *Account) CanSignIn() bool {
	return a.status == StatusActive && a.passwordHash != ""
}

// SetPasswordHash thay băm mật khẩu, dùng khi băm lại bằng tham số mới.
func (a *Account) SetPasswordHash(hash string, now time.Time) {
	a.passwordHash = hash
	a.updatedAt = now
}

// Touch chỉ đổi UpdatedAt sang now, không đổi trường nào khác.
func (a *Account) Touch(now time.Time) { a.updatedAt = now }

// Saved đưa tài khoản sang phiên bản version sau khi store lưu thành công,
// để cập nhật tiếp cùng đối tượng trong một transaction vẫn đúng khóa lạc quan.
func (a *Account) Saved(version int) { a.version = version }

// ID trả khóa chính.
func (a *Account) ID() uuid.UUID { return a.id }

// Kind trả loại tài khoản.
func (a *Account) Kind() AccountKind { return a.kind }

// Email trả email như người dùng nhập.
func (a *Account) Email() string { return a.email }

// EmailNormalized trả email đã chuẩn hóa.
func (a *Account) EmailNormalized() string { return a.emailNorm }

// Username trả tên đăng nhập, nil khi không có.
func (a *Account) Username() *string { return a.username }

// DisplayName trả tên hiển thị.
func (a *Account) DisplayName() string { return a.displayName }

// PasswordHash trả băm mật khẩu, rỗng khi chưa kích hoạt.
func (a *Account) PasswordHash() string { return a.passwordHash }

// Status trả trạng thái.
func (a *Account) Status() AccountStatus { return a.status }

// Version trả số phiên bản để khóa lạc quan.
func (a *Account) Version() int { return a.version }

// CreatedAt trả thời điểm tạo.
func (a *Account) CreatedAt() time.Time { return a.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (a *Account) UpdatedAt() time.Time { return a.updatedAt }

// ActivationToken là token kích hoạt dùng một lần; chỉ giữ băm của token.
type ActivationToken struct {
	id        uuid.UUID
	accountID uuid.UUID
	tokenHash []byte
	expiresAt time.Time
	usedAt    *time.Time
	createdAt time.Time
	updatedAt time.Time
}

// NewActivationToken tạo token kích hoạt hết hạn sau ActivationTTL.
func NewActivationToken(id, accountID uuid.UUID, tokenHash []byte, now time.Time) *ActivationToken {
	return &ActivationToken{
		id: id, accountID: accountID, tokenHash: tokenHash,
		expiresAt: now.Add(ActivationTTL), createdAt: now, updatedAt: now,
	}
}

// RestoreActivationToken dựng lại token kích hoạt từ DB.
func RestoreActivationToken(id, accountID uuid.UUID, tokenHash []byte, expiresAt time.Time,
	usedAt *time.Time, createdAt, updatedAt time.Time) *ActivationToken {
	return &ActivationToken{
		id: id, accountID: accountID, tokenHash: tokenHash, expiresAt: expiresAt,
		usedAt: usedAt, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Use đánh dấu token đã dùng. Token đã dùng hoặc từ đúng thời điểm hết hạn trở đi trả ErrActivationLinkInvalid.
func (t *ActivationToken) Use(now time.Time) error {
	if t.usedAt != nil || !now.Before(t.expiresAt) {
		return ErrActivationLinkInvalid
	}
	t.usedAt = &now
	t.updatedAt = now
	return nil
}

// ID trả khóa chính.
func (t *ActivationToken) ID() uuid.UUID { return t.id }

// AccountID trả tài khoản được kích hoạt.
func (t *ActivationToken) AccountID() uuid.UUID { return t.accountID }

// TokenHash trả SHA-256 của token.
func (t *ActivationToken) TokenHash() []byte { return t.tokenHash }

// ExpiresAt trả thời điểm hết hạn.
func (t *ActivationToken) ExpiresAt() time.Time { return t.expiresAt }

// UsedAt trả thời điểm đã dùng, nil khi chưa dùng.
func (t *ActivationToken) UsedAt() *time.Time { return t.usedAt }

// CreatedAt trả thời điểm tạo.
func (t *ActivationToken) CreatedAt() time.Time { return t.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (t *ActivationToken) UpdatedAt() time.Time { return t.updatedAt }

// NewSecret sinh bí mật 32 byte ngẫu nhiên: plain (base64 URL, không đệm) gửi cho người dùng, hash là SHA-256 để lưu.
func NewSecret() (plain string, hash []byte) {
	b := make([]byte, 32)
	rand.Read(b) // từ Go 1.24 rand.Read không trả lỗi: lỗi hệ thống làm chương trình dừng hẳn.
	plain = base64.RawURLEncoding.EncodeToString(b)
	return plain, HashSecret(plain)
}

// HashSecret trả SHA-256 của chuỗi bí mật.
func HashSecret(plain string) []byte {
	sum := sha256.Sum256([]byte(plain))
	return sum[:]
}
