package command_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

var loginNow = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

const goodPassword = "mat-khau-rat-dai-2026"

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type directTx struct{}

func (directTx) Do(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

// fakeHasher băm kiểu "<tham số>$<mật khẩu>": "cur" là tham số hiện hành, "old" là tham số cũ.
type fakeHasher struct {
	verifyHashes []string
	hashErr      error
	verifies     atomic.Int32 // đếm lần Verify, an toàn khi gọi song song
	mu           sync.Mutex
}

func (h *fakeHasher) Hash(_ context.Context, password string) (string, error) {
	if h.hashErr != nil {
		return "", h.hashErr
	}
	return "cur$" + password, nil
}

func (h *fakeHasher) Verify(_ context.Context, hash, password string) (bool, bool, error) {
	h.verifies.Add(1)
	h.mu.Lock()
	h.verifyHashes = append(h.verifyHashes, hash)
	h.mu.Unlock()
	params, pw, ok := strings.Cut(hash, "$")
	if !ok {
		return false, false, errors.New("hash hỏng")
	}
	return pw == password, params != "cur", nil
}

type fakeAccounts struct {
	app.AccountRepository
	byNorm  map[string]*domain.Account
	reads   []*domain.Account // các lần ByID lần lượt trả; hết thì dùng bản trong byNorm
	updates []string
	updErr  error
}

func (r *fakeAccounts) ByID(_ context.Context, id uuid.UUID) (*domain.Account, error) {
	if len(r.reads) > 0 {
		a := r.reads[0]
		r.reads = r.reads[1:]
		return a, nil
	}
	for _, a := range r.byNorm {
		if a.ID() == id {
			return a, nil
		}
	}
	return nil, apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
}

// ForUpdate trong fake cùng một bản đọc như ByID: khóa thật trên DB sẽ được
// kiểm ở test DB đầy đủ của F-53; fake chỉ cần đưa đúng bản đọc sau khóa.
func (r *fakeAccounts) ForUpdate(ctx context.Context, id uuid.UUID) (*domain.Account, error) {
	return r.ByID(ctx, id)
}

func (r *fakeAccounts) ByIdentifier(_ context.Context, normalized string) (*domain.Account, error) {
	if a, ok := r.byNorm[normalized]; ok {
		return a, nil
	}
	return nil, apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
}

func (r *fakeAccounts) Update(_ context.Context, a *domain.Account) error {
	if r.updErr != nil {
		return r.updErr
	}
	r.updates = append(r.updates, a.PasswordHash())
	return nil
}

type addedSession struct {
	s    domain.Session
	hash []byte
}

type fakeSessions struct {
	app.SessionRepository
	added []addedSession
}

func (r *fakeSessions) Add(_ context.Context, s domain.Session, tokenHash []byte) error {
	r.added = append(r.added, addedSession{s, tokenHash})
	return nil
}

// fakeIssuer ghi lại chủ thể của lần cấp token gần nhất; err khác nil thì từ chối cấp.
type fakeIssuer struct {
	last app.TokenSubject
	err  error
}

func (i *fakeIssuer) Issue(s app.TokenSubject) (string, time.Time, error) {
	if i.err != nil {
		return "", time.Time{}, i.err
	}
	i.last = s
	return "at-" + s.Account.ID().String(), s.AuthTime.Add(5 * time.Minute), nil
}

// fakeAssignments đếm số lần đọc phân công; tài khoản nào cũng là chủ shop.
type fakeAssignments struct {
	app.AssignmentRepository
	reads int
}

func (r *fakeAssignments) Grants(context.Context, uuid.UUID) ([]domain.Grant, error) {
	r.reads++
	return []domain.Grant{{Assignment: domain.Assignment{RoleCode: domain.OwnerRole}, Permissions: domain.Permissions()}}, nil
}

// fakeLimiter đếm lần thử sai trong bộ nhớ theo đúng quy tắc của AttemptRepo thật:
// cùng một cửa sổ và thời gian khóa theo LockDuration; Check trả too_many_attempts
// kèm RetryAfter khi đối tượng còn bị khóa.
type fakeLimiter struct {
	failErr  error
	resetErr error
	fails    map[string]int
	last     map[string]time.Time
	resets   []string
}

func newFakeLimiter() *fakeLimiter {
	return &fakeLimiter{fails: map[string]int{}, last: map[string]time.Time{}}
}

func (l *fakeLimiter) Check(_ context.Context, now time.Time, subjects ...app.AttemptSubject) error {
	for _, s := range subjects {
		if d := domain.LockDuration(l.fails[s.Key], s.Threshold); d > 0 {
			if wait := l.last[s.Key].Add(d).Sub(now); wait > 0 {
				return domain.TooManyAttempts(wait)
			}
		}
	}
	return nil
}

func (l *fakeLimiter) Reserve(_ context.Context, now time.Time, s app.AttemptSubject) error {
	if err := l.Check(context.Background(), now, s); err != nil {
		return err
	}
	// Reserve là đường đếm trước Verify duy nhất; failErr chỉ gây lỗi ở
	// Fail sau Verify nên đường đếm này dùng bộ đếm trực tiếp.
	if now.Sub(l.last[s.Key]) > domain.AttemptWindow {
		l.fails[s.Key] = 0
	}
	l.fails[s.Key]++
	l.last[s.Key] = now
	return nil
}

func (l *fakeLimiter) Fail(_ context.Context, now time.Time, subjects ...app.AttemptSubject) error {
	if l.failErr != nil {
		return l.failErr
	}
	seen := map[string]bool{}
	for _, s := range subjects {
		if seen[s.Key] {
			continue
		}
		seen[s.Key] = true
		if now.Sub(l.last[s.Key]) > domain.AttemptWindow {
			l.fails[s.Key] = 0
		}
		l.fails[s.Key]++
		l.last[s.Key] = now
	}
	return nil
}

func (l *fakeLimiter) Reset(_ context.Context, subject app.AttemptSubject) error {
	if l.resetErr != nil {
		return l.resetErr
	}
	l.resets = append(l.resets, subject.Key)
	delete(l.fails, subject.Key)
	delete(l.last, subject.Key)
	return nil
}

// fakeAuditor ghi lại các entry nhật ký; err khác nil thì từ chối ghi.
type fakeAuditor struct {
	entries []audit.Entry
	err     error
}

func (a *fakeAuditor) Write(_ context.Context, e audit.Entry) error {
	if a.err != nil {
		return a.err
	}
	a.entries = append(a.entries, e)
	return nil
}

type loginFixture struct {
	login       *command.Login
	hasher      *fakeHasher
	accounts    *fakeAccounts
	sessions    *fakeSessions
	issuer      *fakeIssuer
	assignments *fakeAssignments
	limiter     *fakeLimiter
	auditor     *fakeAuditor
}

func newLoginFixture(t *testing.T, accounts ...*domain.Account) loginFixture {
	t.Helper()
	f := loginFixture{
		hasher:      &fakeHasher{},
		accounts:    &fakeAccounts{byNorm: map[string]*domain.Account{}},
		sessions:    &fakeSessions{},
		issuer:      &fakeIssuer{},
		assignments: &fakeAssignments{},
		limiter:     newFakeLimiter(),
		auditor:     &fakeAuditor{},
	}
	for _, a := range accounts {
		f.accounts.byNorm[a.EmailNormalized()] = a
	}
	login, err := command.NewLogin(context.Background(), directTx{}, f.accounts, f.sessions, f.hasher, f.issuer, fixedClock{loginNow}, f.assignments, f.limiter, f.auditor)
	if err != nil {
		t.Fatal(err)
	}
	f.login = login
	f.hasher.verifyHashes = nil // bỏ qua lần băm hash giả lúc khởi tạo
	return f
}

func account(email string, status domain.AccountStatus, hash string) *domain.Account {
	return domain.RestoreAccount(uuid.NewV7(), domain.KindStaff, email, strings.ToLower(email), nil,
		"Chủ", hash, status, 1, loginNow.Add(-time.Hour), loginNow.Add(-time.Hour))
}

func TestLoginNormalizesEmailAndOpensSession(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)

	got, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "CHU@minibox.vn ", Password: goodPassword})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got.AccessToken != "at-"+a.ID().String() || !got.AccessTokenExpiresAt.Equal(loginNow.Add(5*time.Minute)) {
		t.Fatalf("access token = %q, %v", got.AccessToken, got.AccessTokenExpiresAt)
	}
	if !got.SessionExpiresAt.Equal(loginNow.Add(domain.SessionMaxAge)) {
		t.Fatalf("SessionExpiresAt = %v", got.SessionExpiresAt)
	}
	if len(f.sessions.added) != 1 {
		t.Fatalf("thêm %d phiên, muốn 1", len(f.sessions.added))
	}
	added := f.sessions.added[0]
	if added.s.AccountID() != a.ID() || !added.s.AuthenticatedAt().Equal(loginNow) {
		t.Fatalf("phiên sai: %+v", added.s)
	}
	if got.RefreshToken == "" || !bytes.Equal(added.hash, domain.HashSecret(got.RefreshToken)) {
		t.Fatal("phiên phải lưu SHA-256 của refresh token trả về")
	}
	if len(f.accounts.updates) != 0 {
		t.Fatal("hash tham số hiện hành không được băm lại")
	}
	if len(f.hasher.verifyHashes) != 1 {
		t.Fatalf("gọi Verify %d lần, muốn 1", len(f.hasher.verifyHashes))
	}
}

func TestLoginTokenHasOnlyPasswordMethodAndNoPermissions(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got := f.issuer.last
	if !slices.Equal(got.Methods, []string{"pwd"}) || len(got.Permissions) != 0 || !got.AuthTime.Equal(loginNow) {
		t.Fatalf("methods = %v, permissions = %v, auth time = %v", got.Methods, got.Permissions, got.AuthTime)
	}
	if f.assignments.reads != 0 {
		t.Fatalf("đọc phân công %d lần khi phiên chưa có mfa, muốn 0", f.assignments.reads)
	}
}

// Cấp token nằm trong transaction mở phiên: cấp lỗi thì không để lại phiên mồ côi.
func TestLoginIssueFailureRollsBackSession(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	accounts := store.NewAccountRepo(e.pool)
	if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("khóa ký hỏng")
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool), &fakeHasher{},
		&fakeIssuer{err: boom}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn %v", err, boom)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM refresh_session`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("còn %d phiên sau khi cấp token lỗi, muốn 0", n)
	}
}

func TestLoginFailuresAreIndistinguishable(t *testing.T) {
	active := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	pending := account("moi@minibox.vn", domain.StatusPending, "")
	locked := account("khoa@minibox.vn", domain.StatusLocked, "cur$"+goodPassword)

	cases := []struct {
		name, identifier, password string
	}{
		{"sai mật khẩu", "chu@minibox.vn", "sai-mat-khau-2026"},
		{"email lạ", "la@minibox.vn", goodPassword},
		{"chưa kích hoạt", "moi@minibox.vn", goodPassword},
		{"bị khóa", "khoa@minibox.vn", goodPassword},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLoginFixture(t, active, pending, locked)
			_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: tc.identifier, Password: tc.password})

			var ae *apperr.Error
			if !errors.As(err, &ae) || ae.Code != "invalid_credentials" || ae.Kind != apperr.Unauthorized ||
				ae.Detail != domain.ErrInvalidCredentials.Detail {
				t.Fatalf("err = %v, muốn invalid_credentials", err)
			}
			if len(f.hasher.verifyHashes) != 1 {
				t.Fatalf("gọi Verify %d lần, muốn 1", len(f.hasher.verifyHashes))
			}
			if !strings.HasPrefix(f.hasher.verifyHashes[0], "cur$") {
				t.Fatalf("Verify với hash %q, muốn hash có tham số hiện hành", f.hasher.verifyHashes[0])
			}
			if len(f.sessions.added) != 0 || len(f.accounts.updates) != 0 {
				t.Fatal("đăng nhập hỏng không được mở phiên hay băm lại")
			}
			// Lần thử sai phải được đếm vào bộ đếm đăng nhập kể cả khi request trả lỗi.
			if n := f.limiter.fails[app.PasswordSubject(normalizeForTest(tc.identifier)).Key]; n != 1 {
				t.Fatalf("đếm lần thử sai = %d, muốn 1", n)
			}
		})
	}
}

// normalizeForTest lặp lại chuẩn hóa định danh của Login cho test.
func normalizeForTest(raw string) string {
	if email, err := domain.NormalizeEmail(raw); err == nil {
		return email
	}
	return raw
}

func TestLoginRehashesOldParameters(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
	f := newLoginFixture(t, a)

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(f.accounts.updates) != 1 || f.accounts.updates[0] != "cur$"+goodPassword {
		t.Fatalf("updates = %v, muốn băm lại bằng tham số hiện hành", f.accounts.updates)
	}
	if a.PasswordHash() != "cur$"+goodPassword || !a.UpdatedAt().Equal(loginNow) {
		t.Fatalf("tài khoản chưa đổi hash: %q, %v", a.PasswordHash(), a.UpdatedAt())
	}
}

func TestLoginSucceedsWhenRehashFails(t *testing.T) {
	cases := map[string]func(f loginFixture){
		"Update xung đột": func(f loginFixture) {
			f.accounts.updErr = apperr.New(apperr.Conflict, "conflict", "Dữ liệu đã bị thay đổi.")
		},
		"Hash lỗi": func(f loginFixture) { f.hasher.hashErr = errors.New("hết slot băm") },
	}
	for name, breakRehash := range cases {
		t.Run(name, func(t *testing.T) {
			a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
			f := newLoginFixture(t, a)
			breakRehash(f)

			got, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
			if err != nil {
				t.Fatalf("Handle: %v, muốn đăng nhập vẫn thành công", err)
			}
			if got.RefreshToken == "" || len(f.sessions.added) != 1 {
				t.Fatal("phải mở phiên dù băm lại thất bại")
			}
			if len(f.accounts.updates) != 0 {
				t.Fatalf("updates = %v, muốn không lưu hash mới", f.accounts.updates)
			}
		})
	}
}

func TestLoginRejectsAccountLockedDuringVerify(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)
	f.accounts.reads = []*domain.Account{changed(a, a.PasswordHash(), domain.StatusLocked)}

	_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
		t.Fatalf("err = %v, muốn invalid_credentials", err)
	}
	if len(f.sessions.added) != 0 {
		t.Fatal("tài khoản bị khóa trong lúc kiểm tra mật khẩu không được có phiên")
	}
}

// changed trả bản đọc lại của a với hash và trạng thái mới, version tăng một.
func changed(a *domain.Account, hash string, status domain.AccountStatus) *domain.Account {
	return domain.RestoreAccount(a.ID(), a.Kind(), a.Email(), a.EmailNormalized(), nil,
		a.DisplayName(), hash, status, a.Version()+1, a.CreatedAt(), loginNow)
}

func assertInvalidCredentials(t *testing.T, f loginFixture, err error) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
		t.Fatalf("err = %v, muốn invalid_credentials", err)
	}
	if len(f.sessions.added) != 0 || len(f.accounts.updates) != 0 {
		t.Fatalf("không được ghi gì: %d phiên, updates %v", len(f.sessions.added), f.accounts.updates)
	}
}

func TestLoginRejectsPasswordChangedDuringVerify(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
	f := newLoginFixture(t, a)
	f.accounts.reads = []*domain.Account{changed(a, "cur$mat-khau-moi-2026", domain.StatusActive)}

	_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
	assertInvalidCredentials(t, f, err)
	if len(f.hasher.verifyHashes) != 2 || f.hasher.verifyHashes[1] != "cur$mat-khau-moi-2026" {
		t.Fatalf("Verify với %v, muốn kiểm tra lại bằng hash mới", f.hasher.verifyHashes)
	}
}

func TestLoginAcceptsHashUpgradedDuringVerify(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
	f := newLoginFixture(t, a)
	upgraded := changed(a, "cur$"+goodPassword, domain.StatusActive)
	f.accounts.reads = []*domain.Account{upgraded, upgraded}

	got, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got.RefreshToken == "" || len(f.sessions.added) != 1 {
		t.Fatalf("muốn token và đúng một phiên, có %d phiên", len(f.sessions.added))
	}
	if len(f.accounts.updates) != 0 {
		t.Fatalf("updates = %v, hash đã nâng cấp không được băm lại", f.accounts.updates)
	}
}

func TestLoginRejectsHashChangedTwice(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
	f := newLoginFixture(t, a)
	f.accounts.reads = []*domain.Account{
		changed(a, "cur$"+goodPassword, domain.StatusActive),
		changed(a, "new$"+goodPassword, domain.StatusActive),
	}

	_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
	assertInvalidCredentials(t, f, err)
}

func TestLoginRehashNeverOverwritesAChangedHash(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "old$"+goodPassword)
	f := newLoginFixture(t, a)
	// Lần đọc thứ nhất (mở phiên) còn hash đã kiểm tra; lần đọc khi băm lại thấy mật khẩu đã đổi.
	f.accounts.reads = []*domain.Account{a, changed(a, "cur$mat-khau-moi-2026", domain.StatusActive)}

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(f.accounts.updates) != 0 {
		t.Fatalf("updates = %v, không được ghi đè hash đã đổi", f.accounts.updates)
	}
}

// wantTooManyLogin kiểm err là too_many_attempts kèm Retry-After hợp lệ.
func wantTooManyLogin(t *testing.T, err error) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "too_many_attempts" || ae.Kind != apperr.TooManyRequests {
		t.Fatalf("err = %v, muốn too_many_attempts", err)
	}
	if ae.RetryAfter <= 0 || ae.RetryAfter > time.Minute {
		t.Fatalf("RetryAfter = %v, muốn trong (0, 1m]", ae.RetryAfter)
	}
}

func TestLoginThrottlesAfterFiveFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		known bool
	}{
		{"email có thật", true},
		{"email lạ", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLoginFixture(t)
			id := "la@minibox.vn"
			if tc.known {
				a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
				f.accounts.byNorm[a.EmailNormalized()] = a
				id = "chu@minibox.vn"
			}
			in := command.LoginInput{Identifier: id, Password: "sai-mat-khau-2026", Address: "203.0.113.9"}
			for i := 0; i < 5; i++ {
				_, err := f.login.Handle(context.Background(), in)
				var ae *apperr.Error
				if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
					t.Fatalf("lần %d: err = %v, muốn invalid_credentials", i+1, err)
				}
			}
			verifyBefore := len(f.hasher.verifyHashes)
			_, err := f.login.Handle(context.Background(), in)
			wantTooManyLogin(t, err)
			if len(f.hasher.verifyHashes) != verifyBefore {
				t.Fatal("lần 6 bị khóa phải trả too_many_attempts mà không gọi Verify")
			}
		})
	}
}

func TestLoginSuccessResetsAccountCounterNotAddress(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)
	bad := command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"}
	good := command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword, Address: "203.0.113.9"}

	for i := 0; i < 4; i++ {
		if _, err := f.login.Handle(context.Background(), bad); err == nil {
			t.Fatalf("lần %d sai phải lỗi", i+1)
		}
	}
	if _, err := f.login.Handle(context.Background(), good); err != nil {
		t.Fatalf("đăng nhập đúng: %v", err)
	}
	pwKey := app.PasswordSubject("chu@minibox.vn").Key
	addrKey := app.AddressSubject("203.0.113.9").Key
	if !slices.Equal(f.limiter.resets, []string{pwKey}) {
		t.Fatalf("resets = %v, muốn chỉ %q", f.limiter.resets, pwKey)
	}
	if f.limiter.fails[pwKey] != 0 {
		t.Fatalf("bộ đếm tài khoản sau đăng nhập đúng = %d, muốn 0", f.limiter.fails[pwKey])
	}
	if f.limiter.fails[addrKey] != 4 {
		t.Fatalf("bộ đếm IP phải giữ nguyên = %d, muốn 4", f.limiter.fails[addrKey])
	}
	// Sau khi reset, tài khoản đếm lại từ đầu: 5 lần sai mới bị khóa.
	for i := 0; i < 5; i++ {
		_, err := f.login.Handle(context.Background(), bad)
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
			t.Fatalf("lần sai %d sau reset: err = %v, muốn invalid_credentials", i+1, err)
		}
	}
	_, err := f.login.Handle(context.Background(), bad)
	wantTooManyLogin(t, err)
}

func TestLoginSharedCounterForNormalizedIdentifier(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)
	casings := []string{"CHU@minibox.vn ", "chu@minibox.vn", " Chu@Minibox.Vn"}
	for i := range 5 {
		if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: casings[i%len(casings)], Password: "sai-mat-khau-2026"}); err == nil {
			t.Fatal("sai mật khẩu phải lỗi")
		}
	}
	if n := f.limiter.fails[app.PasswordSubject("chu@minibox.vn").Key]; n != 5 {
		t.Fatalf("các dạng chuẩn hóa phải dùng chung bộ đếm = %d, muốn 5", n)
	}
	for key := range f.limiter.fails {
		if strings.HasPrefix(key, "address:") {
			t.Fatal("Address rỗng thì không được tạo bộ đếm theo IP")
		}
	}
	verifyBefore := len(f.hasher.verifyHashes)
	_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "CHU@MINIBOX.VN ", Password: goodPassword})
	wantTooManyLogin(t, err)
	if len(f.hasher.verifyHashes) != verifyBefore {
		t.Fatal("email đã bị khóa tạm không được gọi Verify kể cả khi mật khẩu đúng")
	}
}

// Bộ đếm phải được commit thật trên DB thật dù request đăng nhập trả lỗi.
func TestLoginCommitsAttemptCounter(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	accounts := store.NewAccountRepo(e.pool)
	if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool), &fakeHasher{},
		&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := e.pool.QueryRow(ctx, `SELECT COALESCE((SELECT failure_count FROM attempt_limit WHERE subject = $1), 0)`,
			app.PasswordSubject("chu@minibox.vn").Key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := 0; i < 2; i++ {
		_, err := login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026"})
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
			t.Fatalf("err = %v, muốn invalid_credentials", err)
		}
	}
	if n := count(); n != 2 {
		t.Fatalf("bộ đếm sau 2 lần sai = %d, muốn 2 (phải được commit dù request lỗi)", n)
	}
	if _, err := login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword}); err != nil {
		t.Fatalf("đăng nhập đúng: %v", err)
	}
	if n := count(); n != 0 {
		t.Fatalf("bộ đếm sau đăng nhập đúng = %d, muốn 0", n)
	}
}

func TestLoginParallelWrongGuessesBoundedVerify(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	accounts := store.NewAccountRepo(e.pool)
	hasher := &fakeHasher{}
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool), hasher,
		&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}

	const goroutines = 20
	var wg sync.WaitGroup
	errs := make([]error, goroutines)
	start := make(chan struct{})
	in := command.LoginInput{Identifier: "song-song@minibox.vn", Password: "sai-mat-khau-2026"}
	for i := range goroutines {
		wg.Go(func() {
			<-start
			_, errs[i] = login.Handle(ctx, in)
		})
	}
	close(start)
	wg.Wait()

	if got := hasher.verifies.Load(); got > domain.AccountThreshold {
		t.Fatalf("Verify %d lần song song, muốn tối đa %d", got, domain.AccountThreshold)
	}
	var invalid, tooMany int
	for _, err := range errs {
		var ae *apperr.Error
		if !errors.As(err, &ae) {
			t.Fatalf("err = %v", err)
		}
		switch ae.Code {
		case "invalid_credentials":
			invalid++
		case "too_many_attempts":
			tooMany++
		default:
			t.Fatalf("code = %q, err = %v", ae.Code, err)
		}
	}
	if invalid+tooMany != goroutines {
		t.Fatalf("invalid = %d, too_many = %d, muốn tổng %d", invalid, tooMany, goroutines)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT COALESCE((SELECT failure_count FROM attempt_limit WHERE subject = $1), 0)`,
		app.PasswordSubject("song-song@minibox.vn").Key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != domain.AccountThreshold {
		t.Fatalf("bộ đếm sau burst song song = %d, muốn %d", n, domain.AccountThreshold)
	}
}

// verifyingHasher hủy context khi Verify xong, giả client ngắt ngay sau khi
// server đã kiểm mật khẩu để Handle phải ghi bộ đếm bằng context độc lập.
type verifyingHasher struct {
	fakeHasher
	cancel context.CancelFunc
}

func (h *verifyingHasher) Verify(ctx context.Context, hash, password string) (bool, bool, error) {
	ok, rehash, err := h.fakeHasher.Verify(ctx, hash, password)
	h.cancel()
	return ok, rehash, err
}

// Client ngắt giữa chừng: context hủy sau Verify không ngăn được việc đếm lần thử sai theo IP.
func TestLoginCountsFailureWhenClientDisconnects(t *testing.T) {
	e := newSessionEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	accounts := store.NewAccountRepo(e.pool)
	if err := e.u.Do(context.Background(), func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool),
		&verifyingHasher{cancel: cancel},
		&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}

	_, err = login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
		t.Fatalf("err = %v, muốn invalid_credentials", err)
	}
	var n int
	key := app.AddressSubject("203.0.113.9").Key
	if err := e.pool.QueryRow(context.Background(), `SELECT COALESCE((SELECT failure_count FROM attempt_limit WHERE subject = $1), 0)`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("bộ đếm IP sau client ngắt = %d, muốn 1", n)
	}
}

// Sai mật khẩu của tài khoản có thật ghi đúng một login_failed không người thực hiện;
// email lạ không ghi; mật khẩu đúng chưa ghi login; không entry nào chứa mật khẩu.
func TestLoginAuditsFailedSignIn(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "CHU@minibox.vn ", Password: "sai-mat-khau-2026", Address: "203.0.113.9"}); err == nil {
		t.Fatal("sai mật khẩu phải lỗi")
	}
	if len(f.auditor.entries) != 1 {
		t.Fatalf("ghi %d entry, muốn 1 login_failed", len(f.auditor.entries))
	}
	e := f.auditor.entries[0]
	if e.Action != app.ActionLoginFailed || e.Actor != nil ||
		e.Target.Kind != "account" || e.Target.ID != a.ID() || e.Target.Name != a.DisplayName() {
		t.Fatalf("entry = %+v, muốn login_failed của tài khoản %s", e, a.ID())
	}
	if f.limiter.fails[app.AddressSubject("203.0.113.9").Key] != 1 {
		t.Fatal("Fail theo IP phải được ghi cùng transaction với nhật ký")
	}

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "la@minibox.vn", Password: goodPassword, Address: "203.0.113.9"}); err == nil {
		t.Fatal("email lạ phải lỗi")
	}
	if len(f.auditor.entries) != 1 {
		t.Fatalf("email lạ ghi thêm entry, tổng %d muốn 1", len(f.auditor.entries))
	}

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword, Address: "203.0.113.9"}); err != nil {
		t.Fatalf("đăng nhập đúng: %v", err)
	}
	if len(f.auditor.entries) != 1 {
		t.Fatalf("mật khẩu đúng ghi %d entry, muốn vẫn 1 (login ghi khi xong MFA)", len(f.auditor.entries))
	}

	for _, en := range f.auditor.entries {
		s := fmt.Sprintf("%+v", en)
		if strings.Contains(s, "sai-mat-khau-2026") || strings.Contains(s, goodPassword) {
			t.Fatalf("entry chứa mật khẩu: %s", s)
		}
	}
}

// Tài khoản khóa: mật khẩu đúng không ghi login_failed, mật khẩu sai ghi đúng một.
func TestLoginAuditsLockedAccount(t *testing.T) {
	locked := account("khoa@minibox.vn", domain.StatusLocked, "cur$"+goodPassword)
	f := newLoginFixture(t, locked)

	_, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "khoa@minibox.vn", Password: goodPassword, Address: "203.0.113.9"})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
		t.Fatalf("err = %v, muốn invalid_credentials", err)
	}
	if len(f.auditor.entries) != 0 {
		t.Fatalf("mật khẩu đúng của tài khoản khóa ghi %d entry, muốn 0", len(f.auditor.entries))
	}

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "khoa@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"}); err == nil {
		t.Fatal("sai mật khẩu phải lỗi")
	}
	if len(f.auditor.entries) != 1 || f.auditor.entries[0].Action != app.ActionLoginFailed ||
		f.auditor.entries[0].Target.ID != locked.ID() {
		t.Fatalf("entries = %+v, muốn đúng một login_failed của tài khoản khóa", f.auditor.entries)
	}
}

// Sai mật khẩu không có Address vẫn ghi đúng một login_failed.
func TestLoginAuditsFailedSignInWithoutAddress(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026"}); err == nil {
		t.Fatal("sai mật khẩu phải lỗi")
	}
	if len(f.auditor.entries) != 1 || f.auditor.entries[0].Action != app.ActionLoginFailed ||
		f.auditor.entries[0].Target.ID != a.ID() {
		t.Fatalf("entries = %+v, muốn đúng một login_failed", f.auditor.entries)
	}
}

// Ghi nhật ký cùng transaction với Fail trên DB thật: một lần sai để lại đúng
// một dòng audit_log login_failed không người thực hiện.
func TestLoginAuditsFailedSignInInDB(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	accounts := store.NewAccountRepo(e.pool)
	if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool), &fakeHasher{},
		&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"}); err == nil {
		t.Fatal("sai mật khẩu phải lỗi")
	}
	var n int
	var actorID *uuid.UUID
	var action, targetKind, targetName string
	var targetID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("audit_log có %d dòng sau một lần sai, muốn 1", n)
	}
	if err := e.pool.QueryRow(ctx, `SELECT actor_account_id, action, target_kind, target_id, target_name FROM audit_log`).Scan(
		&actorID, &action, &targetKind, &targetID, &targetName); err != nil {
		t.Fatal(err)
	}
	if actorID != nil || action != app.ActionLoginFailed || targetKind != "account" || targetID != a.ID() || targetName != a.DisplayName() {
		t.Fatalf("dòng audit sai: actor=%v action=%q target=%s/%v/%q", actorID, action, targetKind, targetID, targetName)
	}

	if _, err := login.Handle(ctx, command.LoginInput{Identifier: "la@minibox.vn", Password: goodPassword, Address: "203.0.113.9"}); err == nil {
		t.Fatal("email lạ phải lỗi")
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("email lạ ghi thêm dòng audit, tổng %d muốn 1", n)
	}
}

// Auditor lỗi trên DB thật với Address: kết quả vẫn invalid_credentials và
// không còn dòng address: nào trong attempt_limit, chứng minh Fail và nhật ký
// cùng một transaction.
func TestLoginAuditorFailureRollsBackAddressCounter(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	accounts := store.NewAccountRepo(e.pool)
	if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	auditor := &fakeAuditor{err: errors.New("ghi nhật ký hỏng")}
	login, err := command.NewLogin(ctx, e.u, accounts, store.NewSessionRepo(e.pool), &fakeHasher{},
		&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), auditor)
	if err != nil {
		t.Fatal(err)
	}

	_, err = login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
		t.Fatalf("err = %v, muốn invalid_credentials", err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM attempt_limit WHERE subject LIKE 'address:%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("còn %d dòng address: sau khi auditor lỗi, muốn 0 (cùng transaction)", n)
	}
}

// Lỗi khi ghi bộ đếm sau Verify (Fail theo IP rồi Reset theo tài khoản) không
// đổi kết quả đăng nhập, và cả hai lỗi đều không làm đăng nhập thành khác.
func TestLoginSucceedsWhenCounterWritesFail(t *testing.T) {
	a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
	f := newLoginFixture(t, a)
	f.limiter.failErr = errors.New("ghi bộ đếm hỏng")
	f.limiter.resetErr = errors.New("ghi bộ đếm hỏng")

	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: "sai-mat-khau-2026", Address: "203.0.113.9"}); err == nil {
		t.Fatal("sai mật khẩu phải lỗi")
	} else {
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
			t.Fatalf("khi ghi bộ đếm hỏng err = %v, muốn invalid_credentials", err)
		}
	}
	if _, err := f.login.Handle(context.Background(), command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword, Address: "203.0.113.9"}); err != nil {
		t.Fatalf("đăng nhập đúng vẫn phải thành công khi Reset hỏng: %v", err)
	}
}

// TestLoginRejectsPasswordChangedWhileWaitingForAccountLock kiểm F-53: login
// Verify xong rồi mới mở phiên; trong lúc đó mật khẩu được đổi (và transaction
// đổi mật khẩu thu hồi mọi phiên rồi commit) trước khi phiên mới được thêm.
// Login phải khóa dòng tài khoản trong transaction mở phiên, để đọc sau khóa
// thấy hash mới và từ chối invalid_credentials mà không để lại phiên mới.
// Đăng nhập bình thường vẫn đạt trong cùng môi trường này (case kế dưới).
func TestLoginRejectsPasswordChangedWhileWaitingForAccountLock(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(ctx context.Context, accounts *store.AccountRepo, sessions *store.SessionRepo, locked *domain.Account, now time.Time) error
	}{
		{"mật khẩu đổi", func(ctx context.Context, accounts *store.AccountRepo, sessions *store.SessionRepo, locked *domain.Account, now time.Time) error {
			locked.SetPasswordHash("cur$mat-khau-moi-2026", now)
			if err := accounts.Update(ctx, locked); err != nil {
				return err
			}
			// Đổi mật khẩu thu hồi mọi phiên: dòng account_update TRƯỚC RevokeAll
			// (như ChangePassword) để phiên mở trước commit không sót.
			return sessions.RevokeAll(ctx, locked.ID(), nil, now)
		}},
		{"tài khoản khóa", func(ctx context.Context, accounts *store.AccountRepo, _ *store.SessionRepo, locked *domain.Account, now time.Time) error {
			if err := locked.Lock(now); err != nil {
				return err
			}
			return accounts.Update(ctx, locked)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSessionEnv(t)
			ctx := context.Background()
			accounts := store.NewAccountRepo(e.pool)
			sessions := store.NewSessionRepo(e.pool)
			a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
			if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
				t.Fatal(err)
			}
			// Phiên cũ để đếm đúng: không phiên MỚI nào được thêm sau khi login từ chối.
			oldSess := domain.NewSession(uuid.NewV7(), a.ID(), e.clock.Now())
			_, oldHash := domain.NewSecret()
			if err := e.u.Do(ctx, func(ctx context.Context) error { return sessions.Add(ctx, oldSess, oldHash) }); err != nil {
				t.Fatal(err)
			}

			// Changer giữ khóa dòng tài khoản tới hết transaction.
			// Nó làm thay đổi rồi đóng lockHeld để báo đã khóa xong.
			// Sau đó nó chờ đúng commitGate, không chờ tín hiệu nào khác.
			// Test chỉ đóng commitGate khi login đã xếp hàng chờ khóa.
			// Nhờ vậy login bắt buộc đọc dòng sau khi thay đổi commit.
			// Nếu login không khóa dòng, nó sẽ hoàn thành ngay.
			// Khi đó select dưới sẽ bắt được loginDone và test dừng.
			// Changer giữ khóa dòng tài khoản, làm thay đổi rồi chờ commitGate mới commit.
			lockHeld := make(chan struct{})
			commitGate := make(chan struct{})
			var commitOnce sync.Once
			allowCommit := func() { commitOnce.Do(func() { close(commitGate) }) }
			t.Cleanup(allowCommit)
			changeDone := make(chan error, 1)
			go func() {
				changeDone <- e.u.Do(ctx, func(ctx context.Context) error {
					locked, err := accounts.ForUpdate(ctx, a.ID())
					if err != nil {
						return err
					}
					if err := tc.change(ctx, accounts, sessions, locked, e.clock.Now()); err != nil {
						return err
					}
					close(lockHeld)
					<-commitGate
					return nil
				})
			}()
			select {
			case <-lockHeld:
			case err := <-changeDone:
				t.Fatalf("transaction đổi mật khẩu/thay đổi lỗi trước khi khóa: %v", err)
			}

			// Hook báo khi Verify thành công lần đầu, không chặn login.
			// hookedVerifyHasher chạy afterVerify đúng một lần.
			// Callback chỉ đóng loginAtForUpdate rồi trả về ngay.
			// Login được đi tiếp vào transaction mở phiên bình thường.
			// Không có lần chờ thứ hai và không hẹn giờ nào ở đây.
			loginAtForUpdate := make(chan struct{})
			verifying := &hookedVerifyHasher{afterVerify: func() { close(loginAtForUpdate) }}
			login, err := command.NewLogin(ctx, e.u, accounts, sessions, verifying,
				&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
			if err != nil {
				t.Fatal(err)
			}

			loginDone := make(chan error, 1)
			var tokens app.Tokens
			go func() {
				var terr error
				tokens, terr = login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
				loginDone <- terr
			}()

			// Login đã qua Verify phải đang chờ khóa dòng tài khoản trong transaction mở phiên.
			// waitLockWaiter xác nhận có kết nối đang chờ khóa hàng.
			// Nếu login chưa khóa dòng, nó hoàn thành ngay và để lại phiên mới.
			// Select ngay dưới bắt trường hợp loginDone đóng sớm.
			// Khi đó thông báo kèm số phiên thực tế ở cuối test.
			// Chỉ khi login thật sự chờ khóa mới cho changer commit.
			select {
			case <-loginAtForUpdate:
			case err := <-loginDone:
				t.Fatalf("Login lỗi trước khi vào transaction mở phiên: %v", err)
			}
			waitLockWaiter(t, e.pool)
			select {
			case err := <-loginDone:
				t.Fatalf("Login không được hoàn thành khi đang chờ khóa dòng tài khoản: %v", err)
			default:
			}
			allowCommit()
			if err := <-changeDone; err != nil {
				t.Fatal(err)
			}
			var lerr error
			select {
			case lerr = <-loginDone:
			case <-time.After(10 * time.Second):
				t.Fatal("Login không kết thúc sau khi transaction đổi mật khẩu khóa được thả")
			}
			var ae *apperr.Error
			if !errors.As(lerr, &ae) || ae.Code != "invalid_credentials" || ae.Kind != apperr.Unauthorized ||
				ae.Detail != domain.ErrInvalidCredentials.Detail {
				t.Fatalf("err = %v, muốn invalid_credentials", lerr)
			}
			if tokens.RefreshToken != "" || tokens.AccessToken != "" {
				t.Fatalf("tokens = %+v, muốn rỗng (không cấp token cho lần đăng nhập đã bị đổi/khóa)", tokens)
			}
			// Không phiên MỚI nào: vẫn đúng một phiên cũ (đã thu hồi ở case mật
			// khẩu đổi, còn nguyên ở case khóa nhưng không tăng).
			var n int
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM refresh_session WHERE account_id = $1`, a.ID()).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 1 {
				t.Fatalf("còn %d phiên, muốn 1 (phiên cũ, không phiên mới)", n)
			}
		})
	}

	// Đăng nhập bình thường trong cùng môi trường DB thật vẫn đạt.
	t.Run("bình thường", func(t *testing.T) {
		e := newSessionEnv(t)
		ctx := context.Background()
		accounts := store.NewAccountRepo(e.pool)
		sessions := store.NewSessionRepo(e.pool)
		a := account("chu@minibox.vn", domain.StatusActive, "cur$"+goodPassword)
		if err := e.u.Do(ctx, func(ctx context.Context) error { return accounts.Add(ctx, a) }); err != nil {
			t.Fatal(err)
		}
		login, err := command.NewLogin(ctx, e.u, accounts, sessions, &fakeHasher{},
			&fakeIssuer{}, e.clock, store.NewAssignmentRepo(), store.NewAttemptRepo(), audit.Writer{})
		if err != nil {
			t.Fatal(err)
		}
		toks, err := login.Handle(ctx, command.LoginInput{Identifier: "chu@minibox.vn", Password: goodPassword})
		if err != nil {
			t.Fatalf("đăng nhập bình thường: %v", err)
		}
		if toks.RefreshToken == "" {
			t.Fatal("đăng nhập bình thường phải trả refresh token")
		}
		var n int
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM refresh_session WHERE account_id = $1`, a.ID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("đăng nhập bình thường thêm %d phiên, muốn 1", n)
		}
	})
}

// hookedVerifyHasher chạy afterVerify đúng một lần sau lần Verify thành công
// đầu tiên, không chặn login; nó dùng để báo cho test rằng login sắp sửa vào
// transaction mở phiên. Lần Verify thứ hai (nếu có) không chạy lại callback.
type hookedVerifyHasher struct {
	fakeHasher
	afterVerify func()
	once        sync.Once
}

func (h *hookedVerifyHasher) Verify(ctx context.Context, hash, password string) (bool, bool, error) {
	ok, rehash, err := h.fakeHasher.Verify(ctx, hash, password)
	if ok && h.afterVerify != nil {
		h.once.Do(h.afterVerify)
	}
	return ok, rehash, err
}

// waitAccountLockWaiter chờ đến khi có một kết nối của database đang chờ khóa
// hàng trên dòng account; deadline 10s, poll 10ms, giống waitLockWaiter trong
// enroll_mfa_test.go (bản của sessionEnv vì pool ở đây là app pool).
// waitLockWaiter chờ đến khi có một kết nối của database đang chờ khóa hàng.
