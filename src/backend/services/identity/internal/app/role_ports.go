package app

import (
	"context"

	"minibox/services/identity/internal/domain"
)

// RoleRepository lưu vai trò mẫu và tập quyền của nó. Mọi method chạy trong transaction của ctx.
type RoleRepository interface {
	// All đọc mọi vai trò theo position tăng dần, kèm tập quyền hiện tại.
	All(ctx context.Context) ([]*domain.Role, error)
	// ForUpdate đọc và khóa vai trò theo mã kèm tập quyền; không có trả apperr.NotFound.
	ForUpdate(ctx context.Context, code string) (*domain.Role, error)
	// Save lưu vai trò bằng khóa lạc quan: cập nhật vai trò, thay toàn bộ quyền; version cũ trả apperr.Conflict.
	// Khi thành công store gọi r.Saved(version mới) để cập nhật tiếp cùng đối tượng trong một transaction.
	Save(ctx context.Context, r *domain.Role) error
}
