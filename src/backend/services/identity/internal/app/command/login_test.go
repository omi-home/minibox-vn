package command_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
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
}

func (h *fakeHasher) Hash(_ context.Context, password string) (string, error) {
	if h.hashErr != nil {
		return "", h.hashErr
	}
	return "cur$" + password, nil
}

func (h *fakeHasher) Verify(_ context.Context, hash, password string) (bool, bool, error) {
	h.verifyHashes = append(h.verifyHashes, hash)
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

type fakeIssuer struct{}

func (fakeIssuer) Issue(a domain.Account, authTime time.Time) (string, time.Time, error) {
	return "at-" + a.ID().String(), authTime.Add(5 * time.Minute), nil
}

type loginFixture struct {
	login    *command.Login
	hasher   *fakeHasher
	accounts *fakeAccounts
	sessions *fakeSessions
}

func newLoginFixture(t *testing.T, accounts ...*domain.Account) loginFixture {
	t.Helper()
	f := loginFixture{
		hasher:   &fakeHasher{},
		accounts: &fakeAccounts{byNorm: map[string]*domain.Account{}},
		sessions: &fakeSessions{},
	}
	for _, a := range accounts {
		f.accounts.byNorm[a.EmailNormalized()] = a
	}
	login, err := command.NewLogin(context.Background(), directTx{}, f.accounts, f.sessions, f.hasher, fakeIssuer{}, fixedClock{loginNow})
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
				t.Fatal("đăng nhập hỏng không được ghi gì")
			}
		})
	}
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
