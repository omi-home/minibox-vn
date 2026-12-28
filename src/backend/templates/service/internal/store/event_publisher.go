package store

import (
	"context"

	"minibox/pkg/outbox"
	"minibox/templates/service/contracts"
)

// EventPublisher ghi sự kiện vào bảng outbox trong cùng transaction của nghiệp vụ.
type EventPublisher struct{}

// NewEventPublisher tạo EventPublisher.
func NewEventPublisher() *EventPublisher { return &EventPublisher{} }

// SampleItemCreated ghi sự kiện mặt hàng mẫu vừa được tạo vào outbox.
func (EventPublisher) SampleItemCreated(ctx context.Context, e contracts.SampleItemCreated) error {
	return outbox.Add(ctx, contracts.SampleItemCreatedV1, e)
}
