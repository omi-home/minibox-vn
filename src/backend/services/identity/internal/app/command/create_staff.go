package command

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/contracts"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ErrEmailTaken báo email đã có tài khoản (không phân biệt hoa thường).
var ErrEmailTaken = apperr.New(apperr.Conflict, "email_taken", "Email đã được sử dụng.")

// ErrDisplayNameInvalid báo tên hiển thị rỗng hoặc dài hơn 100 ký tự.
var ErrDisplayNameInvalid = apperr.New(apperr.Validation, "display_name_invalid", "Tên hiển thị không hợp lệ.")

// CreateStaffInput là dữ liệu để tạo nhân viên mới.
type CreateStaffInput struct {
	// DisplayName là tên hiển thị của nhân viên.
	DisplayName string
	// Email là email của nhân viên như người dùng nhập.
	Email string
	// Assignments là các phân công vai trò kèm phạm vi giao cho nhân viên mới.
	Assignments []domain.Assignment
}

// CreateStaffOutput là kết quả tạo nhân viên.
type CreateStaffOutput struct {
	// ID là id của tài khoản nhân viên vừa tạo.
	ID uuid.UUID
	// ActivationToken là token kích hoạt dạng gốc, chỉ trả một lần và không được log.
	ActivationToken string
}

// CreateStaff tạo tài khoản nhân viên ở trạng thái pending kèm link kích hoạt.
type CreateStaff struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	roles       app.RoleRepository
	assignments app.AssignmentRepository
	events      app.EventPublisher
	auditor     app.Auditor
	clock       app.Clock
}

// NewCreateStaff tạo use case CreateStaff.
func NewCreateStaff(tx app.Transactor, accounts app.AccountRepository, roles app.RoleRepository, assignments app.AssignmentRepository, events app.EventPublisher, auditor app.Auditor, clock app.Clock) *CreateStaff {
	return &CreateStaff{tx: tx, accounts: accounts, roles: roles, assignments: assignments, events: events, auditor: auditor, clock: clock}
}

// Handle kiểm tra tên hiển thị và email, kiểm người thực hiện có đủ quyền của các vai trò giao cho
// rồi tạo tài khoản pending, giao phân công, cấp token kích hoạt, phát sự kiện
// identity.AccountRegistered.v1 và ghi nhật ký staff_created trong một transaction.
// Email trùng khác hoa thường trả ErrEmailTaken; tên trống hoặc quá 100 ký tự trả
// ErrDisplayNameInvalid; người thực hiện thiếu quyền của vai trò giao cho trả domain.ErrPrivilegeExceeded.
// Nhật ký ghi After là các Label của phân công, không chứa token kích hoạt.
// Sự kiện chỉ gồm accountId, kind và registeredAt (= now của clock), phát trước khi ghi nhật ký;
// lỗi ở bất kỳ bước nào trong transaction đều rollback cả tài khoản, sự kiện và nhật ký.
func (c *CreateStaff) Handle(ctx context.Context, in CreateStaffInput) (CreateStaffOutput, error) {
	display := strings.TrimSpace(in.DisplayName)
	if display == "" || utf8.RuneCountInString(display) > 100 {
		return CreateStaffOutput{}, ErrDisplayNameInvalid
	}
	norm, err := domain.NormalizeEmail(in.Email)
	if err != nil {
		return CreateStaffOutput{}, err
	}
	if err := domain.ValidateAssignments(in.Assignments); err != nil {
		return CreateStaffOutput{}, err
	}
	plain, hash := domain.NewSecret()
	var newID uuid.UUID
	err = c.tx.Do(ctx, func(ctx context.Context) error {
		if err := ensureCoversRoles(ctx, c.roles, in.Assignments); err != nil {
			return err
		}
		now := c.clock.Now()
		newID = uuid.NewV7()
		acc := domain.NewAccount(newID, domain.KindStaff, strings.TrimSpace(in.Email), norm, display, now)
		if err := c.accounts.Add(ctx, acc); err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) && ae.Kind == apperr.Conflict {
				return ErrEmailTaken
			}
			return err
		}
		if len(in.Assignments) > 0 {
			if err := c.assignments.Replace(ctx, acc.ID(), in.Assignments, now); err != nil {
				return err
			}
		}
		if err := c.accounts.AddActivation(ctx, domain.NewActivationToken(uuid.NewV7(), acc.ID(), hash, now)); err != nil {
			return err
		}
		grants, err := c.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		labels := make([]string, 0, len(grants))
		for _, g := range grants {
			labels = append(labels, g.Label())
		}
		if err := c.events.AccountRegistered(ctx, contracts.AccountRegistered{
			AccountID:    acc.ID(),
			Kind:         string(domain.KindStaff),
			RegisteredAt: now,
		}); err != nil {
			return err
		}
		return c.auditor.Write(ctx, audit.Entry{
			Action: app.ActionStaffCreated,
			Target: audit.Party{Kind: "account", ID: acc.ID(), Name: display},
			After:  labels,
		})
	})
	if err != nil {
		return CreateStaffOutput{}, err
	}
	return CreateStaffOutput{ID: newID, ActivationToken: plain}, nil
}
