package store

import (
	"context"

	"minibox/pkg/outbox"
	"minibox/services/identity/contracts"
)

// EventPublisher ghi sự kiện vào bảng outbox trong cùng transaction của nghiệp vụ.
type EventPublisher struct{}

// NewEventPublisher tạo EventPublisher.
func NewEventPublisher() *EventPublisher { return &EventPublisher{} }

// AccountRegistered ghi sự kiện tài khoản vừa được tạo vào outbox.
func (EventPublisher) AccountRegistered(ctx context.Context, e contracts.AccountRegistered) error {
	return outbox.Add(ctx, contracts.AccountRegisteredV1, e)
}
