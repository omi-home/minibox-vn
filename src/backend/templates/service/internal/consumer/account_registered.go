// Khi chép mẫu: đổi tên queue và sự kiện nhận; giữ việc giải mã body thành ErrMalformed khi hỏng.

// Package consumer chứa các handler nhận sự kiện của service mẫu.
package consumer

import (
	"context"
	"encoding/json"
	"fmt"

	"uuid"

	"minibox/pkg/inbox"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/internal/app/command"
)

// QueueName là tên queue của service mẫu nhận identity.AccountRegistered.v1.
const QueueName = "sample.account-registered"

// AccountRegistered giải mã sự kiện và chuyển cho use case ghi nhớ tài khoản.
func AccountRegistered(h *command.RememberAccount) inbox.Handler {
	return func(ctx context.Context, m inbox.Message) error {
		var e identcontracts.AccountRegistered
		if err := json.Unmarshal(m.Body, &e); err != nil {
			return fmt.Errorf("%w: %w", inbox.ErrMalformed, err)
		}
		if e.AccountID == (uuid.UUID{}) || (e.Kind != "customer" && e.Kind != "staff") || e.RegisteredAt.IsZero() {
			return fmt.Errorf("%w: thiếu accountId, kind sai hoặc thiếu registeredAt", inbox.ErrMalformed)
		}
		return h.Handle(ctx, e.AccountID, e.Kind, e.RegisteredAt)
	}
}
