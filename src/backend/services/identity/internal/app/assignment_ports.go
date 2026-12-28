package app

import (
	"context"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

// AssignmentRepository lưu phân công vai trò kèm phạm vi của tài khoản. Mọi method chạy trong transaction của ctx.
type AssignmentRepository interface {
	// Grants trả các phân công của tài khoản kèm tên và quyền của vai trò, theo thứ tự position của vai trò tăng dần.
	Grants(ctx context.Context, accountID uuid.UUID) ([]domain.Grant, error)
	// Replace thay toàn bộ phân công của tài khoản bằng assignments lúc now; danh sách rỗng xóa hết.
	// Mã vai trò không có trong role trả Validation assignment_invalid và không đổi gì (transaction rollback).
	Replace(ctx context.Context, accountID uuid.UUID, assignments []domain.Assignment, now time.Time) error
	// ActiveOwners đếm số chủ shop đang hoạt động: tài khoản staff trạng thái active có phân công owner toàn hệ thống.
	// Phải gọi AccountRepository.LockOwnerCreation trước đó trong cùng transaction, không sẽ có hai transaction cùng đọc số cũ và để 0 chủ shop.
	ActiveOwners(ctx context.Context) (int, error)
}
