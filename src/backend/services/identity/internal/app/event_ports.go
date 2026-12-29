// Package app chứa use case của identity và các port mà adapter phải cài.
package app

import (
	"context"

	"minibox/services/identity/contracts"
)

// EventPublisher phát sự kiện nghiệp vụ trong cùng transaction với dữ liệu tạo ra nó.
type EventPublisher interface {
	// AccountRegistered ghi sự kiện tài khoản vừa được tạo vào outbox.
	AccountRegistered(ctx context.Context, e contracts.AccountRegistered) error
}
