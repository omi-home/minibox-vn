// Package command chứa các use case làm thay đổi dữ liệu của identity.
package command

import (
	"context"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ResetStaffOutput là kết quả cấp lại link kích hoạt.
type ResetStaffOutput struct {
	// ActivationToken là token kích hoạt dạng gốc, chỉ trả một lần và không được log.
	ActivationToken string
}

// ResetStaff cấp lại link kích hoạt cho một nhân viên đã có, coi như quên mật
// khẩu hoặc mất MFA.
type ResetStaff struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	sessions    app.SessionRepository
	mfa         app.MFARepository
	assignments app.AssignmentRepository
	auditor     app.Auditor
	clock       app.Clock
}

// NewResetStaff tạo use case ResetStaff.
func NewResetStaff(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository, mfa app.MFARepository, assignments app.AssignmentRepository, auditor app.Auditor, clock app.Clock) *ResetStaff {
	return &ResetStaff{tx: tx, accounts: accounts, sessions: sessions, mfa: mfa, assignments: assignments, auditor: auditor, clock: clock}
}

// Handle gọi LockOwnerCreation đầu transaction, đọc và khóa dòng tài khoản bằng
// ForUpdate, kiểm người thực hiện có đủ mọi quyền toàn hệ thống của đối tượng
// (thiếu một quyền thì trả domain.ErrPrivilegeExceeded; không có người thực
// hiện trả Unauthorized), rồi hủy token kích hoạt cũ, đặt lại tài khoản về
// pending không mật khẩu, cấp token mới, thu hồi mọi phiên, xóa MFA và ghi
// nhật ký link_issued. Tài khoản không tồn tại hoặc không phải nhân viên trả
// NotFound; tài khoản đã khóa trả domain.ErrAccountState.
//
// Đọc tài khoản bằng ForUpdate là bắt buộc: EnrollMFA (Task 85) cũng khóa dòng
// tài khoản và chỉ thêm credential khi CanSignIn trên bản vừa khóa, còn Login
// (Task 86) khóa dòng rồi mới so hash và chèn phiên. Giữ khóa liên tục từ lúc
// đọc tới lúc lưu khiến lượt đăng nhập hoặc đăng ký MFA song song không thể
// chen vào giữa lúc kiểm tra và lúc ghi, nên không còn MFA hay phiên nào sót
// lại sau khi cấp lại link.
//
// Lưu tài khoản (accounts.Update) trước, rồi mới RevokeAll và xóa MFA: Update
// là hành động chạm vào dòng tài khoản đang giữ khóa FOR NO KEY UPDATE, để
// transaction song song chờ khóa đọc trạng thái đã đặt lại (pending, không mật
// khẩu) thay vì trạng thái cũ.
//
// Cấp lại link cho chủ shop đang hoạt động duy nhất còn lại sẽ không còn chủ
// shop nào đang hoạt động (tài khoản về pending), nên trả domain.ErrLastOwner:
// kiểm sau khi đã khóa tạo chủ shop và trước khi đổi trạng thái, để hai lần cấp
// lại song song cho hai chủ shop cuối cùng không cùng đọc số cũ và để còn 0 chủ
// shop. Tài khoản chủ shop đang pending hoặc đã khóa không tính vào số chủ shop
// đang hoạt động nên không vướng kiểm này; tài khoản đã khóa sẽ bị
// ErrAccountState chặn ở bước đặt lại. Nhật ký không chứa token kích hoạt.
func (r *ResetStaff) Handle(ctx context.Context, id uuid.UUID) (ResetStaffOutput, error) {
	plain, hash := domain.NewSecret()
	var plainToken string
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		// LockOwnerCreation phải là phép khóa đầu tiên trong transaction, trước
		// ActiveOwners, cùng thứ tự khóa với CreateOwner/Activate/ChangeAssignments
		// để hai transaction cấp lại song song không đọc cùng một số chủ shop cũ.
		if err := r.accounts.LockOwnerCreation(ctx); err != nil {
			return err
		}
		acc, err := r.accounts.ForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if acc.Kind() != domain.KindStaff {
			return apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
		}
		grants, err := r.assignments.Grants(ctx, acc.ID())
		if err != nil {
			return err
		}
		if err := ensureCoversGrants(ctx, grants); err != nil {
			return err
		}
		now := r.clock.Now()
		if err := r.ensureNotLastOwner(ctx, acc, grants); err != nil {
			return err
		}
		if err := r.accounts.DeleteActivations(ctx, acc.ID()); err != nil {
			return err
		}
		if err := acc.ResetAccess(now); err != nil {
			return err
		}
		// Lưu tài khoản trước RevokeAll/xóa MFA để không lượt đăng nhập hay đăng
		// ký MFA nào chạy song song còn sót lại (xem doc của Handle).
		if err := r.accounts.Update(ctx, acc); err != nil {
			return err
		}
		if err := r.accounts.AddActivation(ctx, domain.NewActivationToken(uuid.NewV7(), acc.ID(), hash, now)); err != nil {
			return err
		}
		if err := r.sessions.RevokeAll(ctx, acc.ID(), nil, now); err != nil {
			return err
		}
		if err := r.mfa.Delete(ctx, acc.ID()); err != nil {
			return err
		}
		if err := r.auditor.Write(ctx, audit.Entry{
			Action: app.ActionLinkIssued,
			Target: audit.Party{Kind: "account", ID: acc.ID(), Name: acc.DisplayName()},
		}); err != nil {
			return err
		}
		plainToken = plain
		return nil
	})
	if err != nil {
		return ResetStaffOutput{}, err
	}
	return ResetStaffOutput{ActivationToken: plainToken}, nil
}

// ensureNotLastOwner kiểm tra chủ shop đang hoạt động duy nhất.
// Chủ shop đang hoạt động duy nhất: cấp lại link đưa tài khoản về pending
// nên không còn chủ shop đang hoạt động nào. Kiểm ở đây, trong lúc còn giữ
// khóa tạo chủ shop; ActiveOwners cũng chỉ đếm chủ shop active nên tài
// khoản pending/locked đã không được tính.
// ActiveOwners vẫn đếm chính tài khoản này lúc đọc nên tối thiểu
// là 1; chủ shop duy nhất nghĩa là không còn chủ shop nào khác,
// tức tổng số đếm được là đúng 1.
func (r *ResetStaff) ensureNotLastOwner(ctx context.Context, acc *domain.Account, grants []domain.Grant) error {
	if !domain.IsOwner(grants) || acc.Status() != domain.StatusActive {
		return nil
	}
	n, err := r.assignments.ActiveOwners(ctx)
	if err != nil {
		return err
	}
	if n <= 1 {
		return domain.ErrLastOwner
	}
	return nil
}
