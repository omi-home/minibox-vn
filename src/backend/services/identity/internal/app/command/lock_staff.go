package command

import (
	"context"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// LockStaff khóa và mở khóa tài khoản nhân viên.
type LockStaff struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	sessions    app.SessionRepository
	assignments app.AssignmentRepository
	auditor     app.Auditor
	clock       app.Clock
}

// NewLockStaff tạo use case LockStaff.
func NewLockStaff(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository, assignments app.AssignmentRepository, auditor app.Auditor, clock app.Clock) *LockStaff {
	return &LockStaff{tx: tx, accounts: accounts, sessions: sessions, assignments: assignments, auditor: auditor, clock: clock}
}

// Lock khóa tài khoản nhân viên trong một transaction: khóa việc tạo chủ shop
// (LockOwnerCreation) trước khi đếm chủ shop đang hoạt động, khóa dòng tài khoản
// mục tiêu bằng ForUpdate, kiểm người thực hiện có đủ mọi quyền của phân công
// mục tiêu (thiếu một quyền toàn hệ thống thì trả domain.ErrPrivilegeExceeded;
// không có người thực hiện trả Unauthorized), chặn khóa chủ shop đang hoạt động
// cuối cùng bằng domain.ErrLastOwner, rồi lưu tài khoản trước (accounts.Update)
// mới thu hồi mọi phiên (sessions.RevokeAll) và ghi staff_locked với
// Before/After là trạng thái trước/sau. Tài khoản không tồn tại hoặc không phải
// nhân viên trả NotFound; tài khoản đã locked trả domain.ErrAccountState.
// Thứ tự LockOwnerCreation → ForUpdate → Update → RevokeAll cùng thứ tự khóa với
// ChangeAssignments, ChangePassword và Login.openSession (Task 85, 86), để không
// lượt đăng nhập hay đăng ký MFA nào chạy song song còn sót lại.
func (l *LockStaff) Lock(ctx context.Context, id uuid.UUID) error {
	return l.tx.Do(ctx, func(ctx context.Context) error {
		if err := l.accounts.LockOwnerCreation(ctx); err != nil {
			return err
		}
		acc, err := l.accounts.ForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if acc.Kind() != domain.KindStaff {
			return apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
		}
		grants, err := l.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		if err := ensureCoversGrants(ctx, grants); err != nil {
			return err
		}
		before := acc.Status()
		now := l.clock.Now()
		if domain.IsOwner(grants) && before == domain.StatusActive {
			n, err := l.assignments.ActiveOwners(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return domain.ErrLastOwner
			}
		}
		if err := acc.Lock(now); err != nil {
			return err
		}
		// Lưu tài khoản trước rồi mới thu hồi phiên để không phiên nào chạy song song sót lại.
		if err := l.accounts.Update(ctx, acc); err != nil {
			return err
		}
		if err := l.sessions.RevokeAll(ctx, acc.ID(), nil, now); err != nil {
			return err
		}
		return l.auditor.Write(ctx, audit.Entry{
			Action: app.ActionStaffLocked,
			Target: audit.Party{Kind: "account", ID: acc.ID(), Name: acc.DisplayName()},
			Before: []string{string(before)},
			After:  []string{string(acc.Status())},
		})
	})
}

// Unlock mở khóa tài khoản nhân viên đã locked trong một transaction: kiểm người
// thực hiện có đủ mọi quyền của phân công mục tiêu (thiếu một quyền toàn hệ
// thống thì trả domain.ErrPrivilegeExceeded; không có người thực hiện trả
// Unauthorized), mở khóa về active khi có mật khẩu hoặc pending khi chưa có,
// lưu tài khoản và ghi staff_unlocked với Before/After là trạng thái trước/sau.
// Tài khoản không tồn tại hoặc không phải nhân viên trả NotFound; tài khoản
// không ở trạng thái locked trả domain.ErrAccountState. Mở khóa không thu hồi
// phiên và không cần LockOwnerCreation vì không làm giảm số chủ shop đang hoạt
// động.
func (l *LockStaff) Unlock(ctx context.Context, id uuid.UUID) error {
	return l.tx.Do(ctx, func(ctx context.Context) error {
		acc, err := l.accounts.ForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if acc.Kind() != domain.KindStaff {
			return apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
		}
		grants, err := l.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		if err := ensureCoversGrants(ctx, grants); err != nil {
			return err
		}
		before := acc.Status()
		now := l.clock.Now()
		if err := acc.Unlock(now); err != nil {
			return err
		}
		if err := l.accounts.Update(ctx, acc); err != nil {
			return err
		}
		return l.auditor.Write(ctx, audit.Entry{
			Action: app.ActionStaffUnlocked,
			Target: audit.Party{Kind: "account", ID: acc.ID(), Name: acc.DisplayName()},
			Before: []string{string(before)},
			After:  []string{string(acc.Status())},
		})
	})
}
