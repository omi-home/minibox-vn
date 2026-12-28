package command_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/apperr"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"

	"uuid"
)

// sessionClock là đồng hồ giả, an toàn khi gọi song song.
type sessionClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *sessionClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *sessionClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// sessionIssuer là TokenIssuer giả, mỗi lần cấp một chuỗi khác và ghi lại chủ thể.
type sessionIssuer struct {
	mu   sync.Mutex
	n    int
	last app.TokenSubject
}

func (i *sessionIssuer) Issue(s app.TokenSubject) (string, time.Time, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	i.last = s
	return fmt.Sprintf("access-%s-%d", s.Account.ID(), i.n), time.Time{}, nil
}

// sessionEnv là môi trường test của làm mới phiên và đăng xuất trên DB thật.
type sessionEnv struct {
	pool    *pgxpool.Pool
	u       *uow.UnitOfWork
	clock   *sessionClock
	issuer  *sessionIssuer
	refresh *command.Refresh
	logout  *command.Logout
}

func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	u := uow.New(pool)
	clock := &sessionClock{now: time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)}
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	issuer := &sessionIssuer{}
	return &sessionEnv{
		pool: pool, u: u, clock: clock, issuer: issuer,
		refresh: command.NewRefresh(u, accounts, sessions, issuer, clock, store.NewAssignmentRepo()),
		logout:  command.NewLogout(u, sessions, clock),
	}
}

// signIn thêm tài khoản ở trạng thái status cùng một phiên mở lúc này, trả refresh token và phiên.
func (e *sessionEnv) signIn(t *testing.T, status domain.AccountStatus) (string, domain.Session) {
	t.Helper()
	return e.openSession(t, status, false)
}

// openSession như signIn; mfa thì phiên đã xác nhận mã hai lớp.
func (e *sessionEnv) openSession(t *testing.T, status domain.AccountStatus, mfa bool) (string, domain.Session) {
	t.Helper()
	now := e.clock.Now()
	id := uuid.NewV7()
	a := domain.RestoreAccount(id, domain.KindStaff, id.String()+"@x.vn", id.String()+"@x.vn", nil,
		"Tên", "hash-mat-khau", status, 1, now, now)
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
	if mfa {
		if err := s.ConfirmMFA(now); err != nil {
			t.Fatal(err)
		}
	}
	plain, hash := domain.NewSecret()
	err := e.u.Do(context.Background(), func(ctx context.Context) error {
		if err := store.NewAccountRepo(e.pool).Add(ctx, a); err != nil {
			return err
		}
		return store.NewSessionRepo(e.pool).Add(ctx, s, hash)
	})
	if err != nil {
		t.Fatal(err)
	}
	return plain, s
}

// assign thay phân công của tài khoản.
func (e *sessionEnv) assign(t *testing.T, accountID uuid.UUID, assignments ...domain.Assignment) {
	t.Helper()
	err := e.u.Do(context.Background(), func(ctx context.Context) error {
		return store.NewAssignmentRepo().Replace(ctx, accountID, assignments, e.clock.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// revoked đọc revoked_at của phiên bằng một kết nối riêng của pool, ngoài mọi transaction của lệnh.
func (e *sessionEnv) revoked(t *testing.T, s domain.Session) bool {
	t.Helper()
	ctx := context.Background()
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	var revoked bool
	if err := conn.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM refresh_session WHERE id = $1`, s.ID()).Scan(&revoked); err != nil {
		t.Fatal(err)
	}
	return revoked
}

func wantSessionExpired(t *testing.T, err error) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "session_expired" || ae.Kind != apperr.Unauthorized {
		t.Fatalf("cần session_expired, nhận %v", err)
	}
}

func TestRefreshRotatesTokenAndKeepsSessionExpiry(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	token, s := e.signIn(t, domain.StatusActive)
	seen := map[string]bool{token: true}

	for range 3 {
		e.clock.advance(10 * time.Minute)
		got, err := e.refresh.Handle(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if seen[got.RefreshToken] || got.RefreshToken == "" || got.AccessToken == "" {
			t.Fatalf("token không mới: %+v", got)
		}
		if !got.SessionExpiresAt.Equal(s.ExpiresAt()) {
			t.Fatalf("SessionExpiresAt = %v, cần %v", got.SessionExpiresAt, s.ExpiresAt())
		}
		seen[got.RefreshToken] = true
		token = got.RefreshToken
	}
}

func TestRefreshWithoutMFAHasNoPermissions(t *testing.T) {
	e := newSessionEnv(t)
	token, s := e.signIn(t, domain.StatusActive)
	e.assign(t, s.AccountID(), domain.Assignment{RoleCode: domain.OwnerRole})

	if _, err := e.refresh.Handle(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if got := e.issuer.last; !slices.Equal(got.Methods, []string{"pwd"}) || len(got.Permissions) != 0 {
		t.Fatalf("methods = %v, permissions = %v, muốn [pwd] và không có quyền", got.Methods, got.Permissions)
	}
}

func TestRefreshWithMFACarriesCurrentPermissions(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	token, s := e.openSession(t, domain.StatusActive, true)
	technical := []string{"identity.staff.read", "identity.audit.read"}

	steps := []struct {
		name       string
		assignment domain.Assignment
		want       map[string][]string
	}{
		{"chủ shop", domain.Assignment{RoleCode: domain.OwnerRole}, map[string][]string{"*": domain.Permissions()}},
		{"đổi sang kỹ thuật ở một kho", domain.Assignment{RoleCode: "technical", Warehouses: []string{"kho-hn"}},
			map[string][]string{"wh:kho-hn": technical}},
	}
	for _, step := range steps {
		e.assign(t, s.AccountID(), step.assignment)
		e.clock.advance(time.Minute)
		got, err := e.refresh.Handle(ctx, token)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		token = got.RefreshToken
		subject := e.issuer.last
		if !slices.Equal(subject.Methods, []string{"pwd", "mfa"}) {
			t.Errorf("%s: methods = %v, muốn [pwd mfa]", step.name, subject.Methods)
		}
		if !reflect.DeepEqual(subject.Permissions, step.want) {
			t.Errorf("%s: permissions = %v, muốn %v", step.name, subject.Permissions, step.want)
		}
		if !subject.AuthTime.Equal(s.AuthenticatedAt()) {
			t.Errorf("%s: auth time = %v, muốn giữ %v", step.name, subject.AuthTime, s.AuthenticatedAt())
		}
	}
}

func TestRefreshReuseRevokesSession(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	old, s := e.signIn(t, domain.StatusActive)
	got, err := e.refresh.Handle(ctx, old)
	if err != nil {
		t.Fatal(err)
	}

	_, err = e.refresh.Handle(ctx, old)
	wantSessionExpired(t, err)
	_, err = e.refresh.Handle(ctx, got.RefreshToken)
	wantSessionExpired(t, err)

	// Đọc bằng kết nối khác, ngoài mọi transaction của lệnh: thu hồi đã được commit.
	if !e.revoked(t, s) {
		t.Fatal("phiên chưa bị thu hồi sau khi dùng lại token cũ")
	}
}

func TestRefreshConcurrentSameTokenOnlyOneSucceeds(t *testing.T) {
	e := newSessionEnv(t)
	token, _ := e.signIn(t, domain.StatusActive)
	const n = 10
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			_, errs[i] = e.refresh.Handle(context.Background(), token)
		})
	}
	close(start)
	wg.Wait()

	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantSessionExpired(t, err)
	}
	if ok != 1 {
		t.Fatalf("%d lần làm mới thành công, cần đúng 1", ok)
	}
}

func TestRefreshLockedAccountRevokesSession(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	token, s := e.signIn(t, domain.StatusLocked)
	_, err := e.refresh.Handle(ctx, token)
	wantSessionExpired(t, err)

	// Mở khóa tài khoản: phiên đã thu hồi không được sống lại.
	if _, err := e.pool.Exec(ctx, `UPDATE account SET status = 'active' WHERE id = $1`, s.AccountID()); err != nil {
		t.Fatal(err)
	}
	_, err = e.refresh.Handle(ctx, token)
	wantSessionExpired(t, err)
	if !e.revoked(t, s) {
		t.Fatal("phiên của tài khoản bị khóa chưa bị thu hồi")
	}
}

func TestRefreshUnknownOrIdleTokenFails(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	_, err := e.refresh.Handle(ctx, "khong-co")
	wantSessionExpired(t, err)

	token, _ := e.signIn(t, domain.StatusActive)
	e.clock.advance(domain.SessionIdleTimeout)
	_, err = e.refresh.Handle(ctx, token)
	wantSessionExpired(t, err)
}
