package command_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// verifyEnv thêm VerifyMFA vào confirmEnv, dùng chung DB, đồng hồ và issuer.
type verifyEnv struct {
	*confirmEnv
	verify *command.VerifyMFA
}

func newVerifyEnv(t *testing.T) *verifyEnv {
	t.Helper()
	e := &verifyEnv{confirmEnv: newConfirmEnv(t)}
	e.verify = e.verifyWith(e.issuer)
	return e
}

// verifyWith tạo VerifyMFA trên DB của e với issuer cho trước.
func (e *verifyEnv) verifyWith(issuer app.TokenIssuer) *command.VerifyMFA {
	return command.NewVerifyMFA(e.u, e.accounts, e.sessions, e.mfa, store.NewAssignmentRepo(),
		store.NewAttemptRepo(), audit.Writer{}, issuer, e.clock)
}

// verifyWithAuditor tạo VerifyMFA trên DB của e với auditor cho trước.
func (e *verifyEnv) verifyWithAuditor(auditor app.Auditor) *command.VerifyMFA {
	return command.NewVerifyMFA(e.u, e.accounts, e.sessions, e.mfa, store.NewAssignmentRepo(),
		store.NewAttemptRepo(), auditor, e.issuer, e.clock)
}

// enrolled tạo tài khoản chủ shop đã bật MFA, trả secret TOTP và mã khôi phục. Đồng hồ
// được đẩy qua bước của mã vừa dùng để goodCode kế tiếp là mã mới.
func (e *verifyEnv) enrolled(t *testing.T) (a *domain.Account, secret []byte, recovery []string) {
	t.Helper()
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, a.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, e.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	out, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)})
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	return a, secret, out.RecoveryCodes
}

// logins đếm dòng nhật ký login mà người thực hiện và đối tượng đều là a.
// Lần đăng ký MFA trong enrolled đã ghi sẵn một dòng.
func (e *verifyEnv) logins(t *testing.T, a *domain.Account) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_log
		WHERE action = 'login' AND actor_account_id = $1 AND actor_name = $2
			AND target_kind = 'account' AND target_id = $1 AND target_name = $2`,
		a.ID(), a.DisplayName()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// saved đọc phiên đang lưu của token; token phải còn dùng được.
func (e *verifyEnv) saved(t *testing.T, token string) domain.Session {
	t.Helper()
	var s domain.Session
	if err := e.u.Do(context.Background(), func(ctx context.Context) error {
		got, used, err := e.sessions.ForUpdate(ctx, domain.HashSecret(token))
		if used {
			t.Error("refresh token không được bị xoay")
		}
		s = got
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

// wantPasswordOnly kiểm phiên của token chưa được nâng lên có MFA.
func (e *verifyEnv) wantPasswordOnly(t *testing.T, token string) {
	t.Helper()
	if m := e.saved(t, token).Methods(); !slices.Equal(m, []string{"pwd"}) {
		t.Fatalf("methods = %v, muốn chỉ pwd", m)
	}
}

func TestVerifyMFAUpgradesPasswordSession(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, _ := e.enrolled(t)
	token, s := e.openSession(t, a.ID())
	before := e.logins(t, a)

	// Một lần sai trước đó: mã đúng phải xóa bộ đếm.
	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.badCode(secret)})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if n := e.failures(t, a.ID()); n != 1 {
		t.Fatalf("bộ đếm sau mã sai = %d, muốn 1", n)
	}
	e.wantPasswordOnly(t, token)
	e.clock.Advance(time.Minute)

	got, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.goodCode(secret)})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got.RefreshToken != token || got.AccessToken == "" || !got.SessionExpiresAt.Equal(s.ExpiresAt()) {
		t.Fatalf("Tokens = %+v, muốn giữ refresh token và hạn phiên %v", got, s.ExpiresAt())
	}
	subject := e.issuer.last
	if subject.Account.ID() != a.ID() || !slices.Equal(subject.Methods, []string{"pwd", "mfa"}) || !subject.AuthTime.Equal(e.clock.Now()) {
		t.Fatalf("chủ thể token: methods = %v, auth time = %v", subject.Methods, subject.AuthTime)
	}
	if want := map[string][]string{"*": domain.Permissions()}; !reflect.DeepEqual(subject.Permissions, want) {
		t.Fatalf("Permissions = %v, muốn %v", subject.Permissions, want)
	}
	if saved := e.saved(t, token); !slices.Equal(saved.Methods(), []string{"pwd", "mfa"}) || !saved.AuthenticatedAt().Equal(e.clock.Now()) {
		t.Fatalf("phiên lưu sai: %+v", saved)
	}
	if n := e.logins(t, a); n != before+1 {
		t.Fatalf("ghi thêm %d login, muốn 1", n-before)
	}
	if n := e.failures(t, a.ID()); n != 0 {
		t.Fatalf("bộ đếm sau mã đúng = %d, muốn 0", n)
	}
}

func TestVerifyMFAStepUpRenewsAuthTimeOnly(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, _ := e.enrolled(t)
	token, s := e.openSession(t, a.ID())
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.goodCode(secret)}); err != nil {
		t.Fatal(err)
	}
	before := e.logins(t, a)
	e.clock.Advance(10 * time.Minute)

	got, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.goodCode(secret)})
	if err != nil {
		t.Fatalf("step-up: %v", err)
	}
	if !e.issuer.last.AuthTime.Equal(e.clock.Now()) || !slices.Equal(e.issuer.last.Methods, []string{"pwd", "mfa"}) {
		t.Fatalf("chủ thể token = %+v, muốn auth_time mới", e.issuer.last)
	}
	saved := e.saved(t, token)
	if !saved.AuthenticatedAt().Equal(e.clock.Now()) {
		t.Fatalf("AuthenticatedAt = %v, muốn %v", saved.AuthenticatedAt(), e.clock.Now())
	}
	if !got.SessionExpiresAt.Equal(s.ExpiresAt()) || !saved.ExpiresAt().Equal(s.ExpiresAt()) {
		t.Fatalf("hạn phiên = %v, lưu %v, muốn giữ %v", got.SessionExpiresAt, saved.ExpiresAt(), s.ExpiresAt())
	}
	if n := e.logins(t, a); n != before {
		t.Fatalf("step-up ghi thêm %d login, muốn 0", n-before)
	}
}

func TestVerifyMFATOTPCodeWorksOnce(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, _ := e.enrolled(t)
	first, _ := e.openSession(t, a.ID())
	second, _ := e.openSession(t, a.ID())
	code := e.goodCode(secret)

	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: first, Code: code}); err != nil {
		t.Fatal(err)
	}
	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: second, Code: code})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	e.wantPasswordOnly(t, second)
}

func TestVerifyMFARecoveryCodeWorksOnce(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, _, recovery := e.enrolled(t)
	other, _, _ := e.enrolled(t)
	first, _ := e.openSession(t, a.ID())
	second, _ := e.openSession(t, a.ID())
	foreign, _ := e.openSession(t, other.ID())

	// Mã của tài khoản khác không dùng được và không bị tiêu mất.
	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: foreign, Code: recovery[0]})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")

	// Người dùng gõ chữ thường, thiếu gạch ngang vẫn được nhận.
	typed := strings.ToLower(strings.ReplaceAll(recovery[0], "-", ""))
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: first, Code: typed}); err != nil {
		t.Fatalf("mã khôi phục lần một: %v", err)
	}
	if !slices.Equal(e.issuer.last.Methods, []string{"pwd", "mfa"}) {
		t.Fatalf("methods = %v", e.issuer.last.Methods)
	}
	if n := e.failures(t, a.ID()); n != 0 {
		t.Fatalf("bộ đếm sau mã khôi phục đúng = %d, muốn 0", n)
	}

	_, err = e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: second, Code: recovery[0]})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	e.wantPasswordOnly(t, second)
	if n := e.failures(t, a.ID()); n != 1 {
		t.Fatalf("mã khôi phục đã dùng phải được đếm, bộ đếm = %d", n)
	}
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: second, Code: recovery[1]}); err != nil {
		t.Fatalf("mã khôi phục khác: %v", err)
	}
}

func TestVerifyMFAParallelRecoveryCodeSucceedsOnce(t *testing.T) {
	e := newVerifyEnv(t)
	a, _, recovery := e.enrolled(t)
	// Số lần sai phải dưới ngưỡng khóa để mọi lần gọi đều tới bước so mã.
	const n = domain.AccountThreshold - 1
	tokens := make([]string, n)
	for i := range tokens {
		tokens[i], _ = e.openSession(t, a.ID())
	}
	before := e.logins(t, a)

	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			_, errs[i] = e.verify.Handle(context.Background(), command.VerifyMFAInput{RefreshToken: tokens[i], Code: recovery[0]})
		})
	}
	close(start)
	wg.Wait()

	if codes := countCodes(t, errs); codes[""] != 1 || codes["mfa_code_invalid"] != n-1 {
		t.Fatalf("kết quả = %v, muốn đúng một lần thành công", codes)
	}
	if got := e.logins(t, a) - before; got != 1 {
		t.Fatalf("ghi thêm %d login, muốn 1", got)
	}
}

func TestVerifyMFANotEnabledIsRejected(t *testing.T) {
	e := newVerifyEnv(t)
	a, enrollingToken, _, secret := e.enrolling(t)
	bare := e.addAccount(t, domain.StatusActive, "hash-mat-khau")
	bareToken, _ := e.openSession(t, bare.ID())

	for name, tc := range map[string]struct {
		accountID   uuid.UUID
		token, code string
	}{
		"chưa đăng ký":     {bare.ID(), bareToken, "123456"},
		"đăng ký dở":       {a.ID(), enrollingToken, e.goodCode(secret)},
		"dở, mã khôi phục": {a.ID(), enrollingToken, "ABCD-EFGH"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.verify.Handle(context.Background(), command.VerifyMFAInput{RefreshToken: tc.token, Code: tc.code})
			wantEnrollCode(t, err, apperr.Conflict, "mfa_not_enabled")
			e.wantUntouched(t, tc.accountID)
			if n := e.failures(t, tc.accountID); n != 0 {
				t.Fatalf("mfa_not_enabled không được đếm lần thử, bộ đếm = %d", n)
			}
		})
	}
}

func TestVerifyMFAWrongCodesLockAccountAcrossSessions(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, recovery := e.enrolled(t)
	before := e.logins(t, a)

	// Mỗi lần sai dùng một phiên mới; mã TOTP và mã khôi phục sai chung một bộ đếm.
	var token string
	for i, code := range []string{e.badCode(secret), "ABCD-EFGH", "", "khong-phai-ma", e.badCode(secret)} {
		token, _ = e.openSession(t, a.ID())
		_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: code})
		wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
		if n := e.failures(t, a.ID()); n != i+1 {
			t.Fatalf("bộ đếm sau lần sai %d = %d", i+1, n)
		}
	}

	fresh, _ := e.openSession(t, a.ID())
	for _, tok := range []string{token, fresh} {
		for _, code := range []string{e.goodCode(secret), recovery[0]} {
			_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: tok, Code: code})
			wantTooManyLogin(t, err)
		}
		e.wantPasswordOnly(t, tok)
	}
	if n := e.logins(t, a); n != before {
		t.Fatalf("ghi thêm %d login khi bị khóa tạm", n-before)
	}

	// Hết khóa tạm thì mã khôi phục bị từ chối lúc khóa vẫn còn dùng được.
	e.clock.Advance(time.Minute)
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: fresh, Code: recovery[0]}); err != nil {
		t.Fatalf("sau khi hết khóa: %v", err)
	}
}

func TestVerifyMFARejectsUnusableSession(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(t *testing.T, e *verifyEnv, a *domain.Account, token string) string{
		"token lạ": func(*testing.T, *verifyEnv, *domain.Account, string) string { return "khong-co" },
		"token đã dùng": func(t *testing.T, e *verifyEnv, _ *domain.Account, token string) string {
			t.Helper()
			refresh := command.NewRefresh(e.u, e.accounts, e.sessions, e.issuer, e.clock, store.NewAssignmentRepo())
			if _, err := refresh.Handle(ctx, token); err != nil {
				t.Fatal(err)
			}
			return token
		},
		"phiên đã thu hồi": func(t *testing.T, e *verifyEnv, _ *domain.Account, token string) string {
			t.Helper()
			if err := command.NewLogout(e.u, e.sessions, e.clock).Handle(ctx, token); err != nil {
				t.Fatal(err)
			}
			return token
		},
		"phiên nghỉ quá lâu": func(_ *testing.T, e *verifyEnv, _ *domain.Account, token string) string {
			e.clock.Advance(domain.SessionIdleTimeout)
			return token
		},
		"tài khoản bị khóa": func(t *testing.T, e *verifyEnv, a *domain.Account, token string) string {
			t.Helper()
			if _, err := e.pool.Exec(ctx, `UPDATE account SET status = 'locked' WHERE id = $1`, a.ID()); err != nil {
				t.Fatal(err)
			}
			return token
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			e := newVerifyEnv(t)
			a, secret, _ := e.enrolled(t)
			token, _ := e.openSession(t, a.ID())
			before := e.logins(t, a)
			token = prepare(t, e, a, token)

			_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.goodCode(secret)})
			wantSessionExpired(t, err)
			if n := e.failures(t, a.ID()); n != 0 {
				t.Fatalf("phiên không dùng được không được đếm lần thử, bộ đếm = %d", n)
			}
			if n := e.logins(t, a); n != before {
				t.Fatalf("ghi thêm %d login", n-before)
			}
		})
	}
}

// Cấp token lỗi thì mã khôi phục không được tiêu mất và phiên không được nâng.
func TestVerifyMFAIssueFailureRollsBack(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, _, recovery := e.enrolled(t)
	token, _ := e.openSession(t, a.ID())
	before := e.logins(t, a)
	in := command.VerifyMFAInput{RefreshToken: token, Code: recovery[0]}
	boom := errors.New("khóa ký hỏng")

	got, err := e.verifyWith(&fakeIssuer{err: boom}).Handle(ctx, in)
	if !errors.Is(err, boom) || got != (app.Tokens{}) {
		t.Fatalf("Tokens = %+v, err = %v, muốn rỗng và %v", got, err, boom)
	}
	e.wantPasswordOnly(t, token)
	if n := e.logins(t, a); n != before {
		t.Fatalf("ghi thêm %d login", n-before)
	}
	if _, err := e.verify.Handle(ctx, in); err != nil {
		t.Fatalf("thử lại cùng mã sau rollback: %v", err)
	}
}

// TestVerifyMFAWrongCodeAuditsLoginAndStepUp mã sai khi đăng nhập và khi
// xác thực lại đều ghi mfa_failed; khóa tạm, chưa bật MFA, phiên hết hạn và
// mã đúng thì không ghi.
func TestVerifyMFAWrongCodeAuditsLoginAndStepUp(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, recovery := e.enrolled(t)
	bad := e.badCode(secret)

	// Đăng nhập: phiên chỉ có pwd, mã sai ghi một dòng.
	token, _ := e.openSession(t, a.ID())
	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: bad})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if n := e.mfaFailed(t, a, bad); n != 1 {
		t.Fatalf("sau đăng nhập sai mfa_failed = %d, muốn 1", n)
	}
	if got := e.failures(t, a.ID()); got != 1 {
		t.Fatalf("bộ đếm = %d, muốn 1", got)
	}

	// Mã đúng khi đăng nhập: không ghi thêm, bộ đếm được xóa.
	e.clock.Advance(time.Minute)
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: e.goodCode(secret)}); err != nil {
		t.Fatalf("mã đúng đăng nhập: %v", err)
	}
	if n := e.mfaFailed(t, a, bad); n != 1 {
		t.Fatalf("sau mã đúng mfa_failed = %d, muốn 1", n)
	}
	// Xác thực lại (step-up): mã sai cũng ghi một dòng.
	e.clock.Advance(time.Minute)
	_, err = e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: bad})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if n := e.mfaFailed(t, a, bad); n != 2 {
		t.Fatalf("sau step-up sai mfa_failed = %d, muốn 2", n)
	}

	// Đẩy bộ đếm tới ngưỡng bằng các lần sai trên phiên mới; lần bị khóa không ghi.
	for range 4 {
		fresh, _ := e.openSession(t, a.ID())
		_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: fresh, Code: bad})
		wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	}
	if n := e.mfaFailed(t, a, bad); n != 6 {
		t.Fatalf("sau 6 lần sai mfa_failed = %d, muốn 6", n)
	}
	fresh, _ := e.openSession(t, a.ID())
	_, err = e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: fresh, Code: e.goodCode(secret)})
	wantTooManyLogin(t, err)
	if n := e.mfaFailed(t, a, bad); n != 6 {
		t.Fatalf("khi khóa tạm mfa_failed = %d, muốn 6", n)
	}

	// Hết khóa: mã khôi phục đúng không ghi thêm.
	e.clock.Advance(time.Minute)
	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: fresh, Code: recovery[0]}); err != nil {
		t.Fatalf("hết khóa dùng mã khôi phục: %v", err)
	}
	if n := e.mfaFailed(t, a, bad, recovery[0]); n != 6 {
		t.Fatalf("sau hết khóa mfa_failed = %d, muốn 6", n)
	}
}

// TestVerifyMFAUsedRecoveryCodeAudits mã khôi phục đã dùng ghi mfa_failed.
func TestVerifyMFAUsedRecoveryCodeAudits(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, _, recovery := e.enrolled(t)
	token, _ := e.openSession(t, a.ID())
	made, _ := e.openSession(t, a.ID())

	if _, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: recovery[0]}); err != nil {
		t.Fatalf("lần một: %v", err)
	}
	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: made, Code: recovery[0]})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if n := e.mfaFailed(t, a, recovery[0]); n != 1 {
		t.Fatalf("mã khôi phục đã dùng mfa_failed = %d, muốn 1", n)
	}
	if got := e.failures(t, a.ID()); got != 1 {
		t.Fatalf("bộ đếm = %d, muốn 1", got)
	}
}

// TestVerifyMFANoAuditForNotEnabledOrExpired chưa bật MFA và phiên hết hạn
// không ghi mfa_failed.
func TestVerifyMFANoAuditForNotEnabledOrExpired(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, _, _, _ := e.enrolling(t)
	token, _ := e.openSession(t, a.ID())

	_, err := e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: "123456"})
	wantEnrollCode(t, err, apperr.Conflict, "mfa_not_enabled")
	if n := e.mfaFailed(t, a, "123456"); n != 0 {
		t.Fatalf("chưa bật MFA mfa_failed = %d, muốn 0", n)
	}

	e.clock.Advance(domain.SessionIdleTimeout)
	_, err = e.verify.Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: "123456"})
	wantSessionExpired(t, err)
	if n := e.mfaFailed(t, a, "123456"); n != 0 {
		t.Fatalf("phiên hết hạn mfa_failed = %d, muốn 0", n)
	}
}

// TestConfirmMFAAuditorFailureRollsBackCounter ghi nhật ký lỗi làm rollback
// bộ đếm (Reserve) của ConfirmMFA và trả lỗi đó.
func TestConfirmMFAAuditorFailureRollsBackCounter(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)
	boom := errors.New("ghi nhật ký hỏng")
	bad := e.badCode(secret)
	aud := &fakeAuditor{err: boom}
	_, err := e.withAuditor(aud).Handle(ctx,
		command.ConfirmMFAInput{RefreshToken: token, Code: bad})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn %v", err, boom)
	}
	if got := e.failures(t, a.ID()); got != 0 {
		t.Fatalf("bộ đếm sau rollback = %d, muốn 0", got)
	}
	if len(aud.entries) != 0 {
		t.Fatalf("auditor lỗi không lưu entry, nhận %d", len(aud.entries))
	}
}

// TestVerifyMFAAuditorFailureRollsBackCounter ghi nhật ký lỗi làm rollback
// bộ đếm (Reserve) của VerifyMFA và trả lỗi đó.
func TestVerifyMFAAuditorFailureRollsBackCounter(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, _ := e.enrolled(t)
	token, _ := e.openSession(t, a.ID())
	boom := errors.New("ghi nhật ký hỏng")
	bad := e.badCode(secret)
	aud := &fakeAuditor{err: boom}
	_, err := e.verifyWithAuditor(aud).Handle(ctx,
		command.VerifyMFAInput{RefreshToken: token, Code: bad})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn %v", err, boom)
	}
	if got := e.failures(t, a.ID()); got != 0 {
		t.Fatalf("bộ đếm sau rollback = %d, muốn 0", got)
	}
	if len(aud.entries) != 0 {
		t.Fatalf("auditor lỗi không lưu entry, nhận %d", len(aud.entries))
	}
}

// TestVerifyMFAWrongCodeWritesOneEntry kiểm qua auditor giả: mã sai ghi một
// mfa_failed không chứa mã; mã khôi phục đúng không ghi mfa_failed.
func TestVerifyMFAWrongCodeWritesOneEntry(t *testing.T) {
	e := newVerifyEnv(t)
	ctx := context.Background()
	a, secret, recovery := e.enrolled(t)
	token, _ := e.openSession(t, a.ID())
	bad := e.badCode(secret)

	aud := &fakeAuditor{}
	_, err := e.verifyWithAuditor(aud).Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: bad})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if len(aud.entries) != 1 {
		t.Fatalf("entries sau mã sai = %d, muốn 1", len(aud.entries))
	}
	wantMFAFailedEntry(t, aud.entries[0], a, bad)

	aud.entries = nil
	if _, err := e.verifyWithAuditor(aud).Handle(ctx, command.VerifyMFAInput{RefreshToken: token, Code: recovery[0]}); err != nil {
		t.Fatalf("mã khôi phục đúng: %v", err)
	}
	for _, en := range aud.entries {
		if en.Action == app.ActionMFAFailed {
			t.Fatalf("mã đúng không được ghi mfa_failed: %+v", en)
		}
	}
}
