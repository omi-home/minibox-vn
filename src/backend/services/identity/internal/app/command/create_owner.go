// Package command chứa các use case làm thay đổi dữ liệu của identity.
package command

import (
	"context"
	"strings"

	"uuid"

	"minibox/services/identity/contracts"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// CreateOwnerInput là dữ liệu để tạo chủ shop.
type CreateOwnerInput struct {
	// Email là email của chủ shop như người dùng nhập.
	Email string
	// DisplayName là tên hiển thị.
	DisplayName string
}

// CreateOwnerOutput là kết quả tạo chủ shop.
type CreateOwnerOutput struct {
	// ActivationToken là token kích hoạt dạng gốc, chỉ trả một lần và không được log.
	ActivationToken string
}

// CreateOwner tạo tài khoản chủ shop chưa kích hoạt và cấp link kích hoạt.
// Ở L1 chủ shop là tài khoản staff bất kỳ. Chủ shop mới được giao vai trò
// Chủ shop toàn hệ thống cùng transaction và phát sự kiện
// identity.AccountRegistered.v1. Chạy lại để lấy link mới không phát lần nữa.
type CreateOwner struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	assignments app.AssignmentRepository
	events      app.EventPublisher
	clock       app.Clock
}

// NewCreateOwner tạo use case CreateOwner.
func NewCreateOwner(tx app.Transactor, accounts app.AccountRepository, assignments app.AssignmentRepository, events app.EventPublisher, clock app.Clock) *CreateOwner {
	return &CreateOwner{tx: tx, accounts: accounts, assignments: assignments, events: events, clock: clock}
}

// Handle tạo chủ shop, hoặc cấp link mới và hủy link cũ khi chủ shop cùng email chưa kích hoạt.
// Đã có chủ shop khác email hoặc đã kích hoạt thì trả domain.ErrOwnerExists.
// Chỉ nhánh tạo mới phát identity.AccountRegistered.v1 trong cùng transaction;
// cấp lại link và các nhánh từ chối không phát thêm sự kiện nào.
func (c *CreateOwner) Handle(ctx context.Context, in CreateOwnerInput) (CreateOwnerOutput, error) {
	norm, err := domain.NormalizeEmail(in.Email)
	if err != nil {
		return CreateOwnerOutput{}, err
	}
	plain, hash := domain.NewSecret()
	err = c.tx.Do(ctx, func(ctx context.Context) error {
		if err := c.accounts.LockOwnerCreation(ctx); err != nil {
			return err
		}
		owner, err := c.accounts.Staff(ctx)
		if err != nil {
			return err
		}
		now := c.clock.Now()
		switch {
		case owner == nil:
			owner = domain.NewAccount(uuid.NewV7(), domain.KindStaff, strings.TrimSpace(in.Email), norm,
				strings.TrimSpace(in.DisplayName), now)
			if err := c.accounts.Add(ctx, owner); err != nil {
				return err
			}
			if err := c.assignments.Replace(ctx, owner.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, now); err != nil {
				return err
			}
			if err := c.events.AccountRegistered(ctx, contracts.AccountRegistered{
				AccountID:    owner.ID(),
				Kind:         string(domain.KindStaff),
				RegisteredAt: now,
			}); err != nil {
				return err
			}
		case owner.EmailNormalized() != norm || owner.Status() != domain.StatusPending:
			return domain.ErrOwnerExists
		default:
			if err := c.accounts.DeleteActivations(ctx, owner.ID()); err != nil {
				return err
			}
		}
		return c.accounts.AddActivation(ctx, domain.NewActivationToken(uuid.NewV7(), owner.ID(), hash, now))
	})
	if err != nil {
		return CreateOwnerOutput{}, err
	}
	return CreateOwnerOutput{ActivationToken: plain}, nil
}
