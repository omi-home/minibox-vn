package command

import (
	"context"
	"slices"
	"time"

	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// VerifyMFAInput là dữ liệu để xác minh MFA khi đăng nhập hoặc xác thực lại.
type VerifyMFAInput struct {
	// RefreshToken là refresh token dạng gốc của phiên cần xác minh.
	RefreshToken string
	// Code là mã TOTP 6 số hoặc mã khôi phục.
	Code string
}

// VerifyMFA xác minh lớp thứ hai cho phiên: nâng phiên chỉ có mật khẩu lên có MFA, hoặc
// làm mới auth_time của phiên đã có MFA (step-up).
type VerifyMFA struct {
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

// NewVerifyMFA tạo use case VerifyMFA.
func NewVerifyMFA(tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	mfa app.MFARepository, assignments app.AssignmentRepository, limiter app.AttemptLimiter,
	auditor app.Auditor, issuer app.TokenIssuer, clock app.Clock) *VerifyMFA {
	return &VerifyMFA{tx: tx, accounts: accounts, sessions: sessions, mfa: mfa, assignments: assignments,
		limiter: limiter, auditor: auditor, issuer: issuer, clock: clock}
}

// Handle xác minh mã, trả access token có "mfa" với auth_time mới kèm chính refresh token
// đã gửi lên. Hạn tuyệt đối của phiên không đổi. Nhật ký login chỉ ghi khi phiên có MFA
// lần đầu, không ghi khi step-up.
//
// Thứ tự khóa và lý do không khóa tài khoản, không xoay refresh token như ConfirmMFA.Handle.
//
// Token lạ, đã dùng, phiên hết hạn hoặc tài khoản không đăng nhập được trả
// domain.ErrSessionExpired; chưa bật MFA trả domain.ErrMFANotEnabled. Các lỗi này không
// tính là lần thử. Mã sai được đếm theo tài khoản và commit rồi mới trả
// domain.ErrMFACodeInvalid; quá ngưỡng trả too_many_attempts.
func (c *VerifyMFA) Handle(ctx context.Context, in VerifyMFAInput) (app.Tokens, error) {
	var tokens app.Tokens
	valid := false // mã sai: trả lỗi sau khi commit để bộ đếm không bị rollback
	err := c.tx.Do(ctx, func(ctx context.Context) error {
		s, used, err := lockSession(ctx, c.sessions, domain.HashSecret(in.RefreshToken))
		if err != nil {
			return err
		}
		if used {
			return domain.ErrSessionExpired
		}
		now := c.clock.Now()
		stepUp := slices.Contains(s.Methods(), "mfa")
		// Chỉ đổi bản trong bộ nhớ để loại phiên hết hạn trước khi kiểm mã; lưu khi mã đúng.
		if err := s.ConfirmMFA(now); err != nil {
			return err
		}
		a, err := c.accounts.ByID(ctx, s.AccountID())
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			return domain.ErrSessionExpired
		}

		cred, err := c.mfa.ForUpdate(ctx, a.ID())
		if isNotFound(err) {
			return domain.ErrMFANotEnabled
		}
		if err != nil {
			return err
		}
		if !cred.Confirmed() {
			return domain.ErrMFANotEnabled
		}

		subject := app.MFASubject(a.ID())
		if err := c.limiter.Reserve(ctx, now, subject); err != nil {
			return err
		}
		if valid, err = c.useCode(ctx, cred, in.Code, now); err != nil {
			return err
		}
		if !valid {
			if err := auditMFAFailed(ctx, c.auditor, a); err != nil {
				return err
			}
			return nil
		}
		if err := c.limiter.Reset(ctx, subject); err != nil {
			return err
		}
		if err := c.sessions.Save(ctx, s); err != nil {
			return err
		}
		if !stepUp {
			// Route công khai nên context không có người dùng: ghi rõ người thực hiện.
			self := audit.Party{Kind: "account", ID: a.ID(), Name: a.DisplayName()}
			if err := c.auditor.Write(ctx, audit.Entry{Action: app.ActionLogin, Actor: &self, Target: self}); err != nil {
				return err
			}
		}
		tokens, err = issueTokens(ctx, c.issuer, c.assignments, a, s, in.RefreshToken)
		return err
	})
	if err != nil {
		return app.Tokens{}, err
	}
	if !valid {
		return app.Tokens{}, domain.ErrMFACodeInvalid
	}
	return tokens, nil
}

// auditMFAFailed ghi một dòng mfa_failed không người thực hiện, đối tượng là
// tài khoản a, không chứa mã, trong cùng transaction với bộ đếm MFA.
func auditMFAFailed(ctx context.Context, auditor app.Auditor, a *domain.Account) error {
	return auditor.Write(ctx, audit.Entry{
		Action: app.ActionMFAFailed,
		Target: audit.Party{Kind: "account", ID: a.ID(), Name: a.DisplayName()},
	})
}

// useCode kiểm mã và đánh dấu đã dùng, trả false khi mã sai hoặc đã dùng. Mã khôi phục
// có 8 ký tự nên không lẫn với mã TOTP 6 số. cred phải đang được khóa và đã xác nhận.
func (c *VerifyMFA) useCode(ctx context.Context, cred *domain.TOTPCredential, code string, now time.Time) (bool, error) {
	if recovery, ok := domain.NormalizeRecoveryCode(code); ok {
		return c.mfa.UseRecoveryCode(ctx, cred.AccountID(), domain.HashSecret(recovery), now)
	}
	// Verify chỉ còn lỗi mã sai vì cred đã xác nhận.
	if cred.Verify(code, now) != nil {
		return false, nil
	}
	return true, c.mfa.Save(ctx, cred)
}
