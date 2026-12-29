// Khi chép mẫu: thay mặt hàng mẫu bằng đối tượng của service mới, giữ thứ tự lưu, phát sự kiện, ghi nhật ký trong một transaction.

// Package command chứa các use case ghi của service mẫu.
package command

import (
	"context"

	"uuid"

	"minibox/pkg/audit"
	"minibox/templates/service/contracts"
	"minibox/templates/service/internal/app"
	"minibox/templates/service/internal/domain"
)

// CreateSampleItem tạo mặt hàng mẫu.
type CreateSampleItem struct {
	tx      app.Transactor
	items   app.SampleItemRepository
	events  app.EventPublisher
	auditor app.Auditor
	clock   app.Clock
}

// NewCreateSampleItem tạo use case CreateSampleItem.
func NewCreateSampleItem(tx app.Transactor, items app.SampleItemRepository, events app.EventPublisher, auditor app.Auditor, clock app.Clock) *CreateSampleItem {
	return &CreateSampleItem{tx: tx, items: items, events: events, auditor: auditor, clock: clock}
}

// Handle tạo mặt hàng mẫu tên name và trả id. Dữ liệu, sự kiện
// sample.SampleItemCreated.v1 và nhật ký sample_item_created nằm trong một
// transaction: bước nào lỗi thì không còn gì. Tên sai trả
// domain.ErrSampleItemNameInvalid.
func (c *CreateSampleItem) Handle(ctx context.Context, name string) (uuid.UUID, error) {
	item, err := domain.NewSampleItem(uuid.NewV7(), name, c.clock.Now())
	if err != nil {
		return uuid.UUID{}, err
	}
	err = c.tx.Do(ctx, func(ctx context.Context) error {
		if err := c.items.Add(ctx, item); err != nil {
			return err
		}
		if err := c.events.SampleItemCreated(ctx, contracts.SampleItemCreated{
			ItemID: item.ID(), CreatedAt: item.CreatedAt(),
		}); err != nil {
			return err
		}
		return c.auditor.Write(ctx, audit.Entry{
			Action: app.ActionSampleItemCreated,
			Target: audit.Party{Kind: "sample_item", ID: item.ID(), Name: item.Name()},
			After:  []string{item.Name()},
		})
	})
	if err != nil {
		return uuid.UUID{}, err
	}
	return item.ID(), nil
}
