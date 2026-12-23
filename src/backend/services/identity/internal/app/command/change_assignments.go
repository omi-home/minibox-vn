package command

import (
	"context"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ChangeAssignmentsInput là dữ liệu để đổi phân công vai trò của một tài khoản.
type ChangeAssignmentsInput struct {
	// AccountID là id tài khoản bị đổi phân công.
	AccountID uuid.UUID
	// Version là version tài khoản người gọi đã đọc; cũ hơn version hiện tại thì trả Conflict.
	Version int
	// Assignments là toàn bộ phân công mới; rỗng nghĩa là gỡ hết phân công.
	Assignments []domain.Assignment
}

// ChangeAssignments thay toàn bộ phân công vai trò của một tài khoản và ghi nhật ký
// assignment_changed với Label trước và sau. Phiên của người bị đổi không bị thu hồi:
// quyền mới có hiệu lực ở lần làm mới token kế tiếp.
type ChangeAssignments struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	roles       app.RoleRepository
	assignments app.AssignmentRepository
	auditor     app.Auditor
	clock       app.Clock
}

// NewChangeAssignments tạo use case ChangeAssignments.
func NewChangeAssignments(tx app.Transactor, accounts app.AccountRepository, roles app.RoleRepository, assignments app.AssignmentRepository, auditor app.Auditor, clock app.Clock) *ChangeAssignments {
	return &ChangeAssignments{tx: tx, accounts: accounts, roles: roles, assignments: assignments, auditor: auditor, clock: clock}
}

// Handle kiểm version tài khoản ngay sau khi đọc tài khoản (version cũ trả Conflict
// trước mọi phép kiểm quyền), rồi kiểm người thực hiện có đủ mọi quyền của phân công
// cũ lẫn phân công mới (thiếu quyền toàn hệ thống ở một phía thì trả
// domain.ErrPrivilegeExceeded; không có người thực hiện trả Unauthorized), rồi thay
// phân công trong một transaction. Gỡ vai trò Chủ shop của chủ shop đang hoạt động
// cuối cùng trả domain.ErrLastOwner. Tài khoản không tồn tại hoặc không phải nhân
// viên trả NotFound. Mã vai trò không có trả domain.ErrAssignmentInvalid.
func (c *ChangeAssignments) Handle(ctx context.Context, in ChangeAssignmentsInput) error {
	if err := domain.ValidateAssignments(in.Assignments); err != nil {
		return err
	}
	return c.tx.Do(ctx, func(ctx context.Context) error {
		if err := c.accounts.LockOwnerCreation(ctx); err != nil {
			return err
		}
		acc, err := c.accounts.ByID(ctx, in.AccountID)
		if err != nil {
			return err
		}
		if acc.Kind() != domain.KindStaff {
			return apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
		}
		if in.Version != acc.Version() {
			return apperr.New(apperr.Conflict, "conflict", "Dữ liệu đã bị thay đổi hoặc đã tồn tại.")
		}
		before, err := c.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		if err := ensureCoversGrants(ctx, before); err != nil {
			return err
		}
		if err := ensureCoversRoles(ctx, c.roles, in.Assignments); err != nil {
			return err
		}
		now := c.clock.Now()
		if err := c.assignments.Replace(ctx, acc.ID(), in.Assignments, now); err != nil {
			return err
		}
		if domain.IsOwner(before) && !hasOwnerAssignment(in.Assignments) &&
			acc.Kind() == domain.KindStaff && acc.Status() == domain.StatusActive {
			n, err := c.assignments.ActiveOwners(ctx)
			if err != nil {
				return err
			}
			if n == 0 {
				return domain.ErrLastOwner
			}
		}
		// Tăng version tài khoản bằng khóa lạc quan để chặn ghi đè: Update so khớp
		// version trong SQL. updated_at được đặt qua SetPasswordHash vì domain chưa
		// có hàm cảm ứng (touch) riêng cho tài khoản.
		acc.SetPasswordHash(acc.PasswordHash(), now)
		if err := c.accounts.Update(ctx, acc); err != nil {
			return err
		}
		after, err := c.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		return c.auditor.Write(ctx, audit.Entry{
			Action: app.ActionAssignmentChanged,
			Target: audit.Party{Kind: "account", ID: acc.ID(), Name: acc.DisplayName()},
			Before: grantLabels(before),
			After:  grantLabels(after),
		})
	})
}

// hasOwnerAssignment báo cáo trong assignments có vai trò Chủ shop hay không;
// ValidateAssignments đã bảo đảm Chủ shop không giới hạn phạm vi.
func hasOwnerAssignment(assignments []domain.Assignment) bool {
	for _, a := range assignments {
		if a.RoleCode == domain.OwnerRole {
			return true
		}
	}
	return false
}

// grantLabels trả Label của từng grant, giữ thứ tự grants.
func grantLabels(grants []domain.Grant) []string {
	out := make([]string, 0, len(grants))
	for _, g := range grants {
		out = append(out, g.Label())
	}
	return out
}
