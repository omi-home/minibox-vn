package app

import (
	"context"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

// MFARepository lưu thông tin TOTP và mã khôi phục của tài khoản. Mọi method chạy trong transaction của ctx.
type MFARepository interface {
	// AddIfAbsent thêm credential nếu tài khoản chưa có; đã có thì giữ bản đầu, không trả lỗi.
	AddIfAbsent(ctx context.Context, cred *domain.TOTPCredential) error
	// ForUpdate đọc và khóa credential của tài khoản kèm secret dạng gốc; không có trả apperr.NotFound.
	ForUpdate(ctx context.Context, accountID uuid.UUID) (*domain.TOTPCredential, error)
	// Save lưu credential đã đổi, ví dụ sau Confirm hoặc Verify.
	Save(ctx context.Context, cred *domain.TOTPCredential) error
	// ReplaceRecoveryCodes thay toàn bộ mã khôi phục của tài khoản bằng hashes lúc
	// now. Người gọi phải đã khóa credential bằng ForUpdate trong cùng transaction.
	ReplaceRecoveryCodes(ctx context.Context, accountID uuid.UUID, hashes [][]byte, now time.Time) error
	// UseRecoveryCode đánh dấu mã khớp đã dùng lúc now; đúng một lần duy nhất trả
	// true. Người gọi phải đã khóa credential bằng ForUpdate trong cùng transaction.
	UseRecoveryCode(ctx context.Context, accountID uuid.UUID, hash []byte, now time.Time) (bool, error)
	// Delete xóa credential và mọi mã khôi phục của tài khoản.
	Delete(ctx context.Context, accountID uuid.UUID) error
}
