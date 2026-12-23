// Package app chứa use case của identity và các port mà adapter phải cài.
package app

import (
	"context"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

// AccountRepository lưu tài khoản và token kích hoạt. Mọi method chạy trong transaction của ctx.
// ByID, ByIdentifier, ForUpdate và ActivationForUpdate trả apperr.NotFound khi không có dòng.
type AccountRepository interface {
	// Add thêm tài khoản mới; email trùng trả apperr.Conflict.
	Add(ctx context.Context, a *domain.Account) error
	// Update lưu tài khoản theo khóa lạc quan; version cũ trả apperr.Conflict.
	// Khi thành công store gọi a.Saved(version mới) để cập nhật tiếp cùng đối tượng trong một transaction.
	Update(ctx context.Context, a *domain.Account) error
	// ByID đọc tài khoản theo id.
	ByID(ctx context.Context, id uuid.UUID) (*domain.Account, error)
	// ForUpdate đọc và khóa dòng tài khoản tới hết transaction bằng FOR NO KEY UPDATE:
	// vẫn chặn Update và ForUpdate khác nhưng không chặn FOR KEY SHARE của kiểm khóa ngoại,
	// nên tránh deadlock với luồng chèn dòng tham chiếu tới cùng tài khoản. Tài khoản vừa
	// được khóa được đọc sau khi giữ khóa.
	ForUpdate(ctx context.Context, id uuid.UUID) (*domain.Account, error)
	// ByIdentifier đọc tài khoản theo email đã chuẩn hóa hoặc tên đăng nhập.
	ByIdentifier(ctx context.Context, normalized string) (*domain.Account, error)
	// Staff trả tài khoản nhân viên đầu tiên, hoặc (nil, nil) khi chưa có.
	Staff(ctx context.Context) (*domain.Account, error)
	// LockOwnerCreation khóa việc tạo chủ shop đến hết transaction.
	LockOwnerCreation(ctx context.Context) error
	// AddActivation thêm token kích hoạt.
	AddActivation(ctx context.Context, t *domain.ActivationToken) error
	// ActivationForUpdate đọc và khóa token kích hoạt theo băm.
	ActivationForUpdate(ctx context.Context, hash []byte) (*domain.ActivationToken, error)
	// SaveActivation lưu token kích hoạt đã đổi.
	SaveActivation(ctx context.Context, t *domain.ActivationToken) error
	// DeleteActivations xóa mọi token kích hoạt của tài khoản.
	DeleteActivations(ctx context.Context, accountID uuid.UUID) error
}

// SessionRepository lưu phiên và chuỗi refresh token. Mọi method chạy trong transaction của ctx.
type SessionRepository interface {
	// Add thêm phiên cùng refresh token đầu tiên.
	Add(ctx context.Context, s domain.Session, tokenHash []byte) error
	// ForUpdate đọc và khóa phiên cùng dòng token theo băm refresh token; used báo token đã đổi lấy token mới.
	// Token được đọc sau khi đã giữ khóa, để lần gọi chờ khóa thấy used mới nhất.
	// Không thấy token trả apperr.NotFound.
	ForUpdate(ctx context.Context, tokenHash []byte) (s domain.Session, used bool, err error)
	// Rotate lưu phiên, đánh dấu oldHash đã dùng và thêm newHash.
	Rotate(ctx context.Context, s domain.Session, oldHash, newHash []byte) error
	// Save lưu phiên, ví dụ sau khi thu hồi.
	Save(ctx context.Context, s domain.Session) error
	// RevokeAll thu hồi mọi phiên chưa thu hồi của tài khoản tại now; except khác nil thì phiên đó được giữ lại; nil thì thu hồi tất cả.
	// Phiên đã thu hồi giữ thời điểm cũ.
	RevokeAll(ctx context.Context, accountID uuid.UUID, except *uuid.UUID, now time.Time) error
}

// PasswordHasher băm và kiểm tra mật khẩu.
type PasswordHasher interface {
	// Hash băm mật khẩu bằng tham số hiện hành.
	Hash(ctx context.Context, password string) (string, error)
	// Verify kiểm tra mật khẩu; needsRehash báo hash dùng tham số cũ.
	Verify(ctx context.Context, hash, password string) (ok, needsRehash bool, err error)
}

// TokenSubject là chủ thể của một access token: ai, xác thực lúc nào, bằng cách nào và có quyền gì.
type TokenSubject struct {
	// Account là tài khoản được cấp token.
	Account domain.Account
	// AuthTime là lần xác thực gần nhất của phiên.
	AuthTime time.Time
	// Methods là các cách đã dùng để xác thực: "pwd", "mfa".
	Methods []string
	// Permissions là quyền hiệu lực theo phạm vi: "*", "farm:<mã>" hoặc "wh:<mã>"; rỗng thì token không mang quyền.
	Permissions map[string][]string
}

// TokenIssuer cấp access token.
type TokenIssuer interface {
	// Issue cấp access token cho chủ thể s, trả token và thời điểm hết hạn.
	Issue(s TokenSubject) (string, time.Time, error)
}

// Clock cung cấp thời gian hiện tại.
type Clock interface {
	// Now trả thời điểm hiện tại.
	Now() time.Time
}

// Transactor chạy một khối việc trong một transaction.
type Transactor interface {
	// Do chạy fn trong transaction; fn lỗi thì rollback, ngược lại commit.
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// Tokens là cặp token trả cho client sau khi đăng nhập hoặc làm mới.
type Tokens struct {
	// AccessToken là access token ngắn hạn.
	AccessToken string
	// AccessTokenExpiresAt là thời điểm access token hết hạn.
	AccessTokenExpiresAt time.Time
	// RefreshToken là refresh token dạng gốc, chỉ trả một lần.
	RefreshToken string
	// SessionExpiresAt là thời điểm hết hạn tuyệt đối của phiên.
	SessionExpiresAt time.Time
}
