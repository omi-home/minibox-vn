// Package app chứa use case của service mẫu và các port mà adapter phải cài.
package app

import (
	"context"
	"time"

	"minibox/pkg/audit"
	"minibox/templates/service/contracts"
	"minibox/templates/service/internal/domain"
)

// SampleItemRepository lưu mặt hàng mẫu. Mọi method chạy trong transaction của ctx.
type SampleItemRepository interface {
	// Add thêm mặt hàng mẫu mới.
	Add(ctx context.Context, item *domain.SampleItem) error
}

// EventPublisher phát sự kiện nghiệp vụ trong cùng transaction với dữ liệu tạo ra nó.
type EventPublisher interface {
	// SampleItemCreated ghi sự kiện mặt hàng mẫu vừa được tạo vào outbox.
	SampleItemCreated(ctx context.Context, e contracts.SampleItemCreated) error
}

// Transactor chạy một khối việc trong một transaction.
type Transactor interface {
	// Do chạy fn trong transaction; fn lỗi thì rollback, ngược lại commit.
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// Clock cung cấp thời gian hiện tại.
type Clock interface {
	// Now trả thời điểm hiện tại.
	Now() time.Time
}

// Auditor ghi một dòng nhật ký trong transaction của ctx.
type Auditor interface {
	// Write ghi entry vào audit_log; lỗi làm transaction rollback.
	Write(ctx context.Context, entry audit.Entry) error
}

// ActionSampleItemCreated là mã thao tác tạo mặt hàng mẫu.
const ActionSampleItemCreated = "sample_item_created"
