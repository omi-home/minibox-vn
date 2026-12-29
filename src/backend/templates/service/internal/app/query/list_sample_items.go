// Khi chép mẫu: thay SampleItemView bằng DTO đọc của service mới.

// Package query chứa các use case đọc của service mẫu.
package query

import (
	"context"
	"time"

	"uuid"

	"minibox/templates/service/internal/app"
)

// SampleItemView là một mặt hàng mẫu đã chiếu ra DTO đọc.
type SampleItemView struct {
	// ID là khóa chính.
	ID uuid.UUID
	// Name là tên mặt hàng mẫu.
	Name string
	// CreatedAt là thời điểm tạo.
	CreatedAt time.Time
}

// SampleItemReader đọc mặt hàng mẫu. Mọi method chạy trong transaction của ctx.
type SampleItemReader interface {
	// List trả mọi mặt hàng mẫu theo tên theo thứ tự tiếng Việt.
	List(ctx context.Context) ([]SampleItemView, error)
}

// ListSampleItems đọc danh sách mặt hàng mẫu.
//
// shortcut: trả mọi mặt hàng mẫu, phân trang khi vượt 500 dòng.
type ListSampleItems struct {
	tx     app.Transactor
	reader SampleItemReader
}

// NewListSampleItems tạo use case ListSampleItems.
func NewListSampleItems(tx app.Transactor, reader SampleItemReader) *ListSampleItems {
	return &ListSampleItems{tx: tx, reader: reader}
}

// Handle trả mọi mặt hàng mẫu theo thứ tự của reader.
func (q *ListSampleItems) Handle(ctx context.Context) ([]SampleItemView, error) {
	var items []SampleItemView
	err := q.tx.Do(ctx, func(ctx context.Context) error {
		var err error
		items, err = q.reader.List(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}
