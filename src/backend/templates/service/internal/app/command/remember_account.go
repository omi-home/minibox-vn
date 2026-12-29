// Khi chép mẫu: thay tài khoản đã biết bằng đối tượng sự kiện nhận của service mới, giữ một transaction lưu và ghi nhật ký trong consumer.

// Package command chứa các use case ghi của service mẫu.
package command

import (
	"context"
	"time"

	"uuid"

	"minibox/pkg/audit"
	"minibox/templates/service/internal/app"
)

// RememberAccount ghi nhớ tài khoản từ sự kiện đã đăng ký.
type RememberAccount struct {
	accounts app.KnownAccountRepository
	auditor  app.Auditor
}

// NewRememberAccount tạo use case RememberAccount.
func NewRememberAccount(accounts app.KnownAccountRepository, auditor app.Auditor) *RememberAccount {
	return &RememberAccount{accounts: accounts, auditor: auditor}
}

// Handle lưu tài khoản id với kind và registeredAt rồi ghi nhật ký known_account_remembered không có người thực hiện.
// Lỗi ở bước nào thì transaction của caller rollback cả hai.
func (c *RememberAccount) Handle(ctx context.Context, id uuid.UUID, kind string, registeredAt time.Time) error {
	if err := c.accounts.Save(ctx, id, kind, registeredAt); err != nil {
		return err
	}
	return c.auditor.Write(ctx, audit.Entry{
		Action: app.ActionKnownAccountRemembered,
		Target: audit.Party{Kind: "known_account", ID: id, Name: kind},
		After:  []string{kind},
	})
}
