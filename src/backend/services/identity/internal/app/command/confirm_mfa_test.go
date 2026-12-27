package command_test

import (
	"context"
	"errors"
	"reflect"
	"regexp"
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

// confirmEnv thêm các phụ thuộc thật của ConfirmMFA vào enrollEnv; chỉ issuer là giả.
type confirmEnv struct {
	*enrollEnv
	sessions *store.SessionRepo
	issuer   *sessionIssuer
	confirm  *command.ConfirmMFA
}

func newConfirmEnv(t *testing.T) *confirmEnv {
	t.Helper()
	base := newEnrollEnv(t)
	e := &confirmEnv{enrollEnv: base, sessions: store.NewSessionRepo(base.pool), issuer: &sessionIssuer{}}
	e.confirm = e.withIssuer(e.issuer)
	return e
}

// withIssuer tạo ConfirmMFA trên DB của e với issuer cho trước.
func (e *confirmEnv) withIssuer(issuer app.TokenIssuer) *command.ConfirmMFA {
	return command.NewConfirmMFA(e.u, e.accounts, e.sessions, e.mfa, store.NewAssignmentRepo(),
		store.NewAttemptRepo(), audit.Writer{}, issuer, e.clock)
}

// withAuditor tạo ConfirmMFA trên DB của e với auditor cho trước.
func (e *confirmEnv) withAuditor(auditor app.Auditor) *command.ConfirmMFA {
	return command.NewConfirmMFA(e.u, e.accounts, e.sessions, e.mfa, store.NewAssignmentRepo(),
		store.NewAttemptRepo(), auditor, e.issuer, e.clock)
}

// openSession mở phiên chỉ có mật khẩu cho tài khoản, trả refresh token và phiên.
func (e *confirmEnv) openSession(t *testing.T, accountID uuid.UUID) (string, domain.Session) {
	t.Helper()
	s := domain.NewSession(uuid.NewV7(), accountID, e.clock.Now())
	plain, hash := domain.NewSecret()
	if err := e.u.Do(context.Background(), func(ctx context.Context) error {
		return e.sessions.Add(ctx, s, hash)
	}); err != nil {
		t.Fatal(err)
	}
	return plain, s
}

// enrolling tạo tài khoản đang đăng ký MFA dở cùng một phiên, trả thêm secret TOTP.
func (e *confirmEnv) enrolling(t *testing.T) (a *domain.Account, token string, s domain.Session, secret []byte) {
	t.Helper()
	a = e.addAccount(t, domain.StatusActive, "hash-mat-khau")
	out, err := e.enroll.Handle(context.Background(), a.ID())
	if err != nil {
		t.Fatal(err)
	}
	token, s = e.openSession(t, a.ID())
	return a, token, s, decodeSecret(t, out.Secret)
}

func (e *confirmEnv) goodCode(secret []byte) string {
	return domain.TOTPCode(secret, e.clock.Now().Unix()/30)
}

// badCode trả mã 6 số chắc chắn không khớp bước nào trong khoảng được nhận.
func (e *confirmEnv) badCode(secret []byte) string {
	for _, code := range []string{"000000", "111111", "222222", "333333"} {
		if _, ok := domain.MatchTOTP(secret, code, e.clock.Now(), nil); !ok {
			return code
		}
	}
	panic("ba bước không thể khớp cả bốn mã")
}

// codesContain cho biết chuỗi chứa mã đã gửi (dùng cho test không ghi entry chứa mã).
func codesContain(entry audit.Entry, code string) bool {
	if strings.Contains(entry.Action, code) {
		return true
	}
	if strings.Contains(entry.Target.Name, code) || strings.Contains(entry.Target.ID.String(), code) {
		return true
	}
	for _, v := range append(slices.Clone(entry.Before), entry.After...) {
		if strings.Contains(v, code) {
			return true
		}
	}
	if entry.Actor != nil && (strings.Contains(entry.Actor.Name, code) ||
		strings.Contains(entry.Actor.ID.String(), code)) {
		return true
	}
	return false
}

func (e *confirmEnv) failures(t *testing.T, accountID uuid.UUID) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT COALESCE((SELECT failure_count FROM attempt_limit WHERE subject = $1), 0)`,
		app.MFASubject(accountID).Key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// wantUntouched kiểm lần xác nhận hỏng không bật MFA, không cấp mã khôi phục,
// không nâng phiên và không ghi nhật ký nào khác ngoài mfa_failed của mã sai
// (khi lần gọi là mã sai đã đếm thì hàm này không được dùng).
func (e *confirmEnv) wantUntouched(t *testing.T, accountID uuid.UUID) {
	t.Helper()
	var confirmed, codes, mfaSessions, logs int
	if err := e.pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM totp_credential WHERE account_id = $1 AND confirmed_at IS NOT NULL),
		(SELECT count(*) FROM recovery_code WHERE account_id = $1),
		(SELECT count(*) FROM refresh_session WHERE account_id = $1 AND 'mfa' = ANY(authentication_methods)),
		(SELECT count(*) FROM audit_log WHERE action <> 'mfa_failed')`, accountID).Scan(&confirmed, &codes, &mfaSessions, &logs); err != nil {
		t.Fatal(err)
	}
	if confirmed != 0 || codes != 0 || mfaSessions != 0 || logs != 0 {
		t.Fatalf("credential xác nhận = %d, mã khôi phục = %d, phiên mfa = %d, nhật ký = %d; muốn đều 0",
			confirmed, codes, mfaSessions, logs)
	}
}

func TestConfirmMFAEnablesMFAAndUpgradesSession(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, s, secret := e.enrolling(t)
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, a.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, e.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	// Một lần sai trước đó: mã đúng phải xóa bộ đếm.
	if _, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.badCode(secret)}); err == nil {
		t.Fatal("mã sai phải lỗi")
	}
	e.clock.Advance(time.Minute)

	code := e.goodCode(secret)
	got, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: code})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	format := regexp.MustCompile(`^[2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{4}$`)
	distinct := map[string]bool{}
	for _, c := range got.RecoveryCodes {
		if !format.MatchString(c) {
			t.Errorf("mã khôi phục %q sai dạng", c)
		}
		distinct[c] = true
	}
	if len(got.RecoveryCodes) != 10 || len(distinct) != 10 {
		t.Fatalf("%d mã khôi phục, %d mã khác nhau, muốn 10", len(got.RecoveryCodes), len(distinct))
	}

	if got.Tokens.RefreshToken != token || got.Tokens.AccessToken == "" || !got.Tokens.SessionExpiresAt.Equal(s.ExpiresAt()) {
		t.Fatalf("Tokens = %+v, muốn giữ refresh token và hạn phiên %v", got.Tokens, s.ExpiresAt())
	}
	subject := e.issuer.last
	if subject.Account.ID() != a.ID() || !slices.Equal(subject.Methods, []string{"pwd", "mfa"}) || !subject.AuthTime.Equal(e.clock.Now()) {
		t.Fatalf("chủ thể token: methods = %v, auth time = %v", subject.Methods, subject.AuthTime)
	}
	if want := map[string][]string{"*": domain.Permissions()}; !reflect.DeepEqual(subject.Permissions, want) {
		t.Fatalf("Permissions = %v, muốn %v", subject.Permissions, want)
	}

	// Trạng thái đã lưu: phiên có mfa, refresh token còn dùng được, credential đã xác nhận.
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		saved, used, err := e.sessions.ForUpdate(ctx, domain.HashSecret(token))
		if err != nil {
			return err
		}
		if used || !slices.Equal(saved.Methods(), []string{"pwd", "mfa"}) || !saved.AuthenticatedAt().Equal(e.clock.Now()) ||
			!saved.ExpiresAt().Equal(s.ExpiresAt()) {
			t.Errorf("phiên lưu sai: used = %v, %+v", used, saved)
		}
		cred, err := e.mfa.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		if !cred.Confirmed() || cred.LastUsedStep() == nil {
			t.Error("credential phải đã xác nhận và nhớ bước vừa dùng")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.failures(t, a.ID()); n != 0 {
		t.Errorf("bộ đếm sau mã đúng = %d, muốn 0", n)
	}

	e.wantEnrolmentAudit(t, a)

	// Không nơi nào trong hai bảng vừa ghi chứa mã khôi phục, mã TOTP hay refresh token dạng gốc.
	var dump string
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT string_agg(r::text, ' ') FROM recovery_code r) || ' ' ||
		(SELECT string_agg(concat_ws(' ', action, actor_name, target_kind, target_name,
			before_values::text, after_values::text), ' ') FROM audit_log)`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	for _, plain := range append(slices.Clone(got.RecoveryCodes), token) {
		if strings.Contains(dump, plain) || strings.Contains(dump, strings.ReplaceAll(plain, "-", "")) {
			t.Fatal("DB chứa mã khôi phục hoặc refresh token dạng gốc")
		}
	}
	var auditCode int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE $1 = ANY(before_values || after_values)`, code).Scan(&auditCode); err != nil {
		t.Fatal(err)
	}
	if auditCode != 0 {
		t.Fatal("nhật ký chứa mã TOTP")
	}

	// Mọi mã trả về đều dùng được đúng một lần.
	for _, c := range got.RecoveryCodes {
		for _, want := range []bool{true, false} {
			if err := e.u.Do(ctx, func(ctx context.Context) error {
				ok, err := e.mfa.UseRecoveryCode(ctx, a.ID(), domain.HashSecret(c), e.clock.Now())
				if ok != want {
					t.Errorf("UseRecoveryCode = %v, muốn %v", ok, want)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// wantEnrolmentAudit kiểm nhật ký có đúng mfa_enrolled rồi login, người thực hiện và đối tượng là a.
func (e *confirmEnv) wantEnrolmentAudit(t *testing.T, a *domain.Account) {
	t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT action, actor_account_id, actor_name, target_kind, target_id, target_name FROM audit_log WHERE action IN ('mfa_enrolled','login') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action, actorName, kind, targetName string
		var actorID, targetID uuid.UUID
		if err := rows.Scan(&action, &actorID, &actorName, &kind, &targetID, &targetName); err != nil {
			t.Fatal(err)
		}
		if actorID != a.ID() || targetID != a.ID() || kind != "account" || actorName != a.DisplayName() || targetName != a.DisplayName() {
			t.Errorf("%s: actor = %v %q, target = %s %v %q", action, actorID, actorName, kind, targetID, targetName)
		}
		actions = append(actions, action)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(actions, []string{"mfa_enrolled", "login"}) {
		t.Fatalf("nhật ký = %v, muốn [mfa_enrolled login]", actions)
	}
}

func TestConfirmMFAWrongCodesLockAccountTemporarily(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)

	for i := range 5 {
		_, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.badCode(secret)})
		wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
		// Đọc ngoài transaction của lệnh: bộ đếm đã commit dù lệnh trả lỗi.
		if n := e.failures(t, a.ID()); n != i+1 {
			t.Fatalf("bộ đếm sau lần sai %d = %d", i+1, n)
		}
	}

	// Mã đúng và phiên mới cũng không vượt được khóa tạm.
	other, _ := e.openSession(t, a.ID())
	for _, tok := range []string{token, other} {
		_, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: tok, Code: e.goodCode(secret)})
		wantTooManyLogin(t, err)
	}
	e.wantUntouched(t, a.ID())

	// Hết khóa tạm thì mã đúng lại dùng được.
	e.clock.Advance(time.Minute)
	if _, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)}); err != nil {
		t.Fatalf("sau khi hết khóa: %v", err)
	}
}

func TestConfirmMFAParallelWrongCodesStayBounded(t *testing.T) {
	e := newConfirmEnv(t)
	a, token, _, secret := e.enrolling(t)
	const n = 12
	errs := e.parallel(n, command.ConfirmMFAInput{RefreshToken: token, Code: e.badCode(secret)})

	codes := countCodes(t, errs)
	if codes["mfa_code_invalid"] != domain.AccountThreshold || codes["too_many_attempts"] != n-domain.AccountThreshold {
		t.Fatalf("kết quả = %v, muốn %d mã được kiểm tra", codes, domain.AccountThreshold)
	}
	if got := e.failures(t, a.ID()); got != domain.AccountThreshold {
		t.Fatalf("bộ đếm = %d, muốn %d", got, domain.AccountThreshold)
	}
}

func TestConfirmMFAParallelSameCodeSucceedsOnce(t *testing.T) {
	e := newConfirmEnv(t)
	a, token, _, secret := e.enrolling(t)
	const n = 8
	errs := e.parallel(n, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)})

	codes := countCodes(t, errs)
	if codes[""] != 1 || codes["mfa_already_enabled"] != n-1 {
		t.Fatalf("kết quả = %v, muốn đúng một lần thành công", codes)
	}
	e.wantEnrolmentAudit(t, a)
	if got := e.failures(t, a.ID()); got != 0 {
		t.Fatalf("mfa_already_enabled không được đếm là lần thử sai, bộ đếm = %d", got)
	}
}

// parallel gọi confirm n lần cùng lúc với in, trả lỗi của từng lần.
func (e *confirmEnv) parallel(n int, in command.ConfirmMFAInput) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			_, errs[i] = e.confirm.Handle(context.Background(), in)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// countCodes đếm theo mã lỗi; thành công đếm vào khóa rỗng.
func countCodes(t *testing.T, errs []error) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, err := range errs {
		var ae *apperr.Error
		switch {
		case err == nil:
			out[""]++
		case errors.As(err, &ae):
			out[ae.Code]++
		default:
			t.Fatalf("lỗi ngoài hợp đồng: %v", err)
		}
	}
	return out
}

func TestConfirmMFARejectsUnusableSession(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(t *testing.T, e *confirmEnv, a *domain.Account, token string) string{
		"token lạ": func(*testing.T, *confirmEnv, *domain.Account, string) string { return "khong-co" },
		"token đã dùng": func(t *testing.T, e *confirmEnv, _ *domain.Account, token string) string {
			t.Helper()
			refresh := command.NewRefresh(e.u, e.accounts, e.sessions, e.issuer, e.clock, store.NewAssignmentRepo())
			if _, err := refresh.Handle(ctx, token); err != nil {
				t.Fatal(err)
			}
			return token
		},
		"phiên đã thu hồi": func(t *testing.T, e *confirmEnv, _ *domain.Account, token string) string {
			t.Helper()
			if err := command.NewLogout(e.u, e.sessions, e.clock).Handle(ctx, token); err != nil {
				t.Fatal(err)
			}
			return token
		},
		"phiên nghỉ quá lâu": func(_ *testing.T, e *confirmEnv, _ *domain.Account, token string) string {
			e.clock.Advance(domain.SessionIdleTimeout)
			return token
		},
		"tài khoản bị khóa": func(t *testing.T, e *confirmEnv, a *domain.Account, token string) string {
			t.Helper()
			if _, err := e.pool.Exec(ctx, `UPDATE account SET status = 'locked' WHERE id = $1`, a.ID()); err != nil {
				t.Fatal(err)
			}
			return token
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			e := newConfirmEnv(t)
			a, token, _, secret := e.enrolling(t)
			token = prepare(t, e, a, token)

			_, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)})
			wantSessionExpired(t, err)
			e.wantUntouched(t, a.ID())
			if n := e.mfaFailed(t, a); n != 0 {
				t.Fatalf("phiên không dùng được không được ghi mfa_failed, nhận %d", n)
			}
			if n := e.failures(t, a.ID()); n != 0 {
				t.Fatalf("phiên không dùng được không được đếm lần thử, bộ đếm = %d", n)
			}
		})
	}
}

func TestConfirmMFAWithoutEnrolmentIsRejected(t *testing.T) {
	e := newConfirmEnv(t)
	a := e.addAccount(t, domain.StatusActive, "hash-mat-khau")
	token, _ := e.openSession(t, a.ID())

	_, err := e.confirm.Handle(context.Background(), command.ConfirmMFAInput{RefreshToken: token, Code: "123456"})
	wantEnrollCode(t, err, apperr.Conflict, "mfa_not_enabled")
	e.wantUntouched(t, a.ID())
	if n := e.mfaFailed(t, a, "123456"); n != 0 {
		t.Fatalf("chưa đăng ký không được ghi mfa_failed, nhận %d", n)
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

// Cấp token lỗi thì không được bật MFA: người dùng chưa thấy mã khôi phục nào.
func TestConfirmMFAIssueFailureRollsBack(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)
	in := command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)}
	boom := errors.New("khóa ký hỏng")

	got, err := e.withIssuer(&fakeIssuer{err: boom}).Handle(ctx, in)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn %v", err, boom)
	}
	if len(got.RecoveryCodes) != 0 {
		t.Fatal("lệnh lỗi không được trả mã khôi phục")
	}
	e.wantUntouched(t, a.ID())
	if _, err := e.confirm.Handle(ctx, in); err != nil {
		t.Fatalf("thử lại cùng mã sau rollback: %v", err)
	}
}

// mfaFailed đếm dòng mfa_failed có đối tượng là a; kiểm actor null
// và các cột còn lại, và không entry nào chứa mã đã gửi.
func (e *confirmEnv) mfaFailed(t *testing.T, a *domain.Account, codes ...string) int {
	t.Helper()
	const q = `SELECT actor_account_id, actor_name, target_kind, target_id, target_name,
		before_values, after_values, action FROM audit_log WHERE action = 'mfa_failed'`
	rows, err := e.pool.Query(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var n int
	for rows.Next() {
		n++
		var actorID *string
		var actorName *string
		var kind, targetName, action string
		var targetID uuid.UUID
		var before, after []string
		if err := rows.Scan(&actorID, &actorName, &kind, &targetID, &targetName, &before, &after,
			&action); err != nil {
			t.Fatal(err)
		}
		if actorID != nil || (actorName != nil && *actorName != "") {
			t.Errorf("mfa_failed có người thực hiện")
		}
		if kind != "account" || targetID != a.ID() || targetName != a.DisplayName() {
			t.Errorf("mfa_failed đối tượng sai: %s %v %q", kind, targetID, targetName)
		}
		if len(before) != 0 || len(after) != 0 {
			t.Errorf("mfa_failed chứa giá trị: trước %v sau %v", before, after)
		}
		if action != "mfa_failed" {
			t.Errorf("action = %q, muốn mfa_failed", action)
		}
		if len(codes) > 0 {
			for _, c := range codes {
				if strings.Contains(targetName, c) || strings.Contains(action, c) ||
					slices.Contains(before, c) || slices.Contains(after, c) {
					t.Error("entry chứa mã")
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

// wrongCodeAudit kiểm số dòng mfa_failed của a và không entry nào chứa mã.
func wrongCodeAudit(t *testing.T, e *confirmEnv, a *domain.Account, code string, want int) {
	t.Helper()
	if got := e.mfaFailed(t, a, code); got != want {
		t.Fatalf("mfa_failed = %d, muốn %d", got, want)
	}
}

// wantMFAFailedEntry kiểm entry là mfa_failed: không actor, target là a, không chứa mã.
func wantMFAFailedEntry(t *testing.T, e audit.Entry, a *domain.Account, code string) {
	t.Helper()
	if e.Action != app.ActionMFAFailed {
		t.Fatalf("action = %q, muốn mfa_failed", e.Action)
	}
	if e.Actor != nil {
		t.Fatalf("actor = %+v, muốn nil", e.Actor)
	}
	if e.Target.Kind != "account" || e.Target.ID != a.ID() || e.Target.Name != a.DisplayName() {
		t.Fatalf("target = %+v, muốn account %v %q", e.Target, a.ID(), a.DisplayName())
	}
	if len(e.Before) != 0 || len(e.After) != 0 {
		t.Fatalf("before/after = %v/%v, muốn rỗng", e.Before, e.After)
	}
	if codesContain(e, code) {
		t.Fatalf("entry chứa mã %q: %+v", code, e)
	}
}

// TestConfirmMFAWrongCodeAuditsOnce mỗi mã sai khi đăng ký ghi một mfa_failed,
// khóa tạm không ghi thêm, mã đúng không ghi.
func TestConfirmMFAWrongCodeAuditsOnce(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)
	bad := e.badCode(secret)

	for range 5 {
		_, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: bad})
		wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	}
	wrongCodeAudit(t, e, a, bad, 5)

	// Đang khóa tạm: không kiểm mã nên không ghi thêm.
	_, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: bad})
	wantTooManyLogin(t, err)
	wrongCodeAudit(t, e, a, bad, 5)
	if got := e.failures(t, a.ID()); got != 5 {
		t.Fatalf("bộ đếm = %d, muốn 5", got)
	}

	// Hết khóa, mã đúng: không ghi mfa_failed.
	e.clock.Advance(time.Minute)
	if _, err := e.confirm.Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)}); err != nil {
		t.Fatalf("mã đúng: %v", err)
	}
	wrongCodeAudit(t, e, a, bad, 5)
}

// TestConfirmMFAWrongCodeWritesOneEntry kiểm qua auditor giả: mã sai ghi một
// mfa_failed không chứa mã; mã đúng không ghi mfa_failed.
func TestConfirmMFAWrongCodeWritesOneEntry(t *testing.T) {
	e := newConfirmEnv(t)
	ctx := context.Background()
	a, token, _, secret := e.enrolling(t)
	bad := e.badCode(secret)

	aud := &fakeAuditor{}
	_, err := e.withAuditor(aud).Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: bad})
	wantEnrollCode(t, err, apperr.Validation, "mfa_code_invalid")
	if len(aud.entries) != 1 {
		t.Fatalf("entries sau mã sai = %d, muốn 1", len(aud.entries))
	}
	wantMFAFailedEntry(t, aud.entries[0], a, bad)

	aud.entries = nil
	e.clock.Advance(time.Minute)
	if _, err := e.withAuditor(aud).Handle(ctx, command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)}); err != nil {
		t.Fatalf("mã đúng: %v", err)
	}
	for _, en := range aud.entries {
		if en.Action == app.ActionMFAFailed {
			t.Fatalf("mã đúng không được ghi mfa_failed: %+v", en)
		}
	}
}

// holdSessionLock khóa dòng phiên của token trong một transaction khác; khóa
// được nhả khi gọi release, muộn nhất là lúc test kết thúc.
func (e *confirmEnv) holdSessionLock(t *testing.T, token string) (release func()) {
	t.Helper()
	held, unlock := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- e.u.Do(context.Background(), func(ctx context.Context) error {
			if _, _, err := e.sessions.ForUpdate(ctx, domain.HashSecret(token)); err != nil {
				return err
			}
			close(held)
			<-unlock
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("không khóa được phiên: %v", err)
	}
	release = sync.OnceFunc(func() {
		close(unlock)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	return release
}

// mfaRows gộp mọi dòng phiên, MFA, bộ đếm và nhật ký thành một chuỗi để so
// trước và sau một lần gọi bị từ chối.
func (e *confirmEnv) mfaRows(t *testing.T) string {
	t.Helper()
	var dump string
	if err := e.pool.QueryRow(context.Background(), `SELECT concat_ws(E'\n',
		(SELECT string_agg(r::text, E'\n' ORDER BY r::text) FROM refresh_session r),
		(SELECT string_agg(r::text, E'\n' ORDER BY r::text) FROM totp_credential r),
		(SELECT string_agg(r::text, E'\n' ORDER BY r::text) FROM recovery_code r),
		(SELECT string_agg(r::text, E'\n' ORDER BY r::text) FROM attempt_limit r),
		(SELECT string_agg(r::text, E'\n' ORDER BY r::text) FROM audit_log r))`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	return dump
}

// wantExpiredAfterLockWait gọi call khi transaction khác giữ khóa phiên, đẩy
// đồng hồ qua hạn phiên lúc call đang chờ khóa rồi nhả khóa: call phải trả
// domain.ErrSessionExpired và không đổi gì.
func (e *confirmEnv) wantExpiredAfterLockWait(t *testing.T, token string, s domain.Session, call func() error) {
	t.Helper()
	before := e.mfaRows(t)
	release := e.holdSessionLock(t, token)
	done := make(chan error, 1)
	go func() { done <- call() }()
	waitLockWaiter(t, e.pool)
	e.clock.Advance(s.ExpiresAt().Sub(e.clock.Now()) + time.Second)
	release()
	select {
	case err := <-done:
		if !errors.Is(err, domain.ErrSessionExpired) {
			t.Fatalf("err = %v, muốn %v", err, domain.ErrSessionExpired)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("lệnh không kết thúc sau khi khóa được nhả")
	}
	if after := e.mfaRows(t); after != before {
		t.Fatalf("dữ liệu bị đổi:\ntrước:\n%s\nsau:\n%s", before, after)
	}
}

// TestConfirmMFASessionExpiresWhileWaitingLock giờ được đọc sau khi có khóa
// phiên, nên phiên hết hạn trong lúc chờ bị từ chối.
func TestConfirmMFASessionExpiresWhileWaitingLock(t *testing.T) {
	e := newConfirmEnv(t)
	_, token, s, secret := e.enrolling(t)
	in := command.ConfirmMFAInput{RefreshToken: token, Code: e.goodCode(secret)}
	e.wantExpiredAfterLockWait(t, token, s, func() error {
		_, err := e.confirm.Handle(context.Background(), in)
		return err
	})
}
