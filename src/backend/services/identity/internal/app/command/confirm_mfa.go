package command

import (
	"context"
	"time"

	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// ConfirmMFAInput là dữ liệu để xác nhận đăng ký MFA.
type ConfirmMFAInput struct {
	// RefreshToken là refresh token dạng gốc của phiên đang đăng ký.
	RefreshToken string
	// Code là mã TOTP 6 số từ ứng dụng xác thực.
	Code string
}

// ConfirmMFAOutput là kết quả bật MFA thành công.
type ConfirmMFAOutput struct {
	// RecoveryCodes là 10 mã khôi phục dạng gốc, chỉ trả một lần.
	RecoveryCodes []string
	// Tokens là access token mới có "mfa" kèm chính refresh token đã gửi lên.
	Tokens app.Tokens
}

// ConfirmMFA xác nhận đăng ký MFA bằng mã TOTP đầu tiên và nâng phiên hiện tại lên có MFA.
type ConfirmMFA struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	sessions    app.SessionRepository
	mfa         app.MFARepository
	assignments app.AssignmentRepository
	limiter     app.AttemptLimiter
	auditor     app.Auditor
	issuer      app.TokenIssuer
	clock       app.Clock
}

// NewConfirmMFA tạo use case ConfirmMFA.
func NewConfirmMFA(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	mfa app.MFARepository, assignments app.AssignmentRepository, limiter app.AttemptLimiter,
	auditor app.Auditor, issuer app.TokenIssuer, clock app.Clock) *ConfirmMFA {
	return &ConfirmMFA{tx: tx, accounts: accounts, sessions: sessions, mfa: mfa, assignments: assignments,
		limiter: limiter, auditor: auditor, issuer: issuer, clock: clock}
}

// Handle bật MFA cho tài khoản của phiên, trả mã khôi phục và access token có "mfa".
// Refresh token không xoay, để tab khác đang giữ nó không bị coi là dùng lại token.
//
// Mọi việc nằm trong một transaction, khóa theo thứ tự phiên, MFA, bộ đếm. Tài khoản
// được đọc mà không khóa: thao tác quản trị khóa tài khoản trước rồi mới thu hồi phiên,
// nên khóa tài khoản sau phiên ở đây sẽ gây deadlock.
//
// Token lạ, đã dùng, phiên hết hạn hoặc tài khoản không đăng nhập được trả
// domain.ErrSessionExpired; chưa bắt đầu đăng ký trả domain.ErrMFANotEnabled; đã bật trả
// domain.ErrMFAAlreadyEnabled. Các lỗi này không tính là lần thử. Mã sai được đếm và
// commit rồi mới trả domain.ErrMFACodeInvalid; quá ngưỡng trả too_many_attempts.
func (c *ConfirmMFA) Handle(ctx context.Context, in ConfirmMFAInput) (ConfirmMFAOutput, error) {
	var out ConfirmMFAOutput
	var codeErr error // mã sai: trả sau khi commit để bộ đếm không bị rollback
	err := c.tx.Do(ctx, func(ctx context.Context) error {
		now := c.clock.Now()
		s, a, cred, _, err := lockMFAForSession(ctx, now, in.RefreshToken, c.sessions, c.accounts, c.mfa)
		if err != nil {
			return err
		}
		if cred.Confirmed() {
			return domain.ErrMFAAlreadyEnabled
		}
		return c.confirmMFAInTx(ctx, in, now, s, a, cred, &out, &codeErr)
	})
	if err != nil {
		return ConfirmMFAOutput{}, err
	}
	if codeErr != nil {
		return ConfirmMFAOutput{}, codeErr
	}
	return out, nil
}

// confirmMFAInTx chạy trong transaction của Handle sau preamble: đếm một lần
// thử, kiểm mã TOTP đầu tiên và bật MFA thành công thì Reset bộ đếm, lưu
// credential, thay mã khôi phục, lưu phiên, ghi mfa_enrolled và login rồi
// cấp token. Mã sai ghi mã vào codeErr và trả nil để bộ đếm được commit; lỗi
// ghi nhật ký thắng mã sai và làm transaction rollback.
func (c *ConfirmMFA) confirmMFAInTx(ctx context.Context, in ConfirmMFAInput, now time.Time, s domain.Session, a *domain.Account, cred *domain.TOTPCredential, out *ConfirmMFAOutput, codeErr *error) error {
	subject := app.MFASubject(a.ID())
	if err := c.limiter.Reserve(ctx, now, subject); err != nil {
		return err
	}
	if *codeErr = cred.Confirm(in.Code, now); *codeErr != nil {
		if err := auditMFAFailed(ctx, c.auditor, a); err != nil {
			*codeErr = nil // lỗi ghi nhật ký thắng mã sai; transaction rollback bên dưới
			return err
		}
		return nil
	}
	if err := c.limiter.Reset(ctx, subject); err != nil {
		return err
	}

	if err := c.mfa.Save(ctx, cred); err != nil {
		return err
	}
	plain, hashes := domain.NewRecoveryCodes()
	if err := c.mfa.ReplaceRecoveryCodes(ctx, a.ID(), hashes, now); err != nil {
		return err
	}
	if err := c.sessions.Save(ctx, s); err != nil {
		return err
	}
	// Route công khai nên context không có người dùng: ghi rõ người thực hiện.
	self := audit.Party{Kind: "account", ID: a.ID(), Name: a.DisplayName()}
	for _, action := range []string{app.ActionMFAEnrolled, app.ActionLogin} {
		if err := c.auditor.Write(ctx, audit.Entry{Action: action, Actor: &self, Target: self}); err != nil {
			return err
		}
	}
	tokens, err := issueTokens(ctx, c.issuer, c.assignments, a, s, in.RefreshToken)
	if err != nil {
		return err
	}
	*out = ConfirmMFAOutput{RecoveryCodes: plain, Tokens: tokens}
	return nil
}
