package command_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/apperr"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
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

// sessionIssuer là TokenIssuer giả, mỗi lần cấp một chuỗi khác.
type sessionIssuer struct {
	mu sync.Mutex
	n  int
}

func (i *sessionIssuer) Issue(a domain.Account, _ time.Time) (string, time.Time, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	return fmt.Sprintf("access-%s-%d", a.ID(), i.n), time.Time{}, nil
}

// sessionEnv là môi trường test của làm mới phiên và đăng xuất trên DB thật.
type sessionEnv struct {
	pool    *pgxpool.Pool
	u       *uow.UnitOfWork
	clock   *sessionClock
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
	return &sessionEnv{
		pool: pool, u: u, clock: clock,
		refresh: command.NewRefresh(u, accounts, sessions, &sessionIssuer{}, clock),
		logout:  command.NewLogout(u, sessions, clock),
	}
}

// signIn thêm tài khoản ở trạng thái status cùng một phiên mở lúc này, trả refresh token và phiên.
func (e *sessionEnv) signIn(t *testing.T, status domain.AccountStatus) (string, domain.Session) {
	t.Helper()
	now := e.clock.Now()
	id := uuid.NewV7()
	a := domain.RestoreAccount(id, domain.KindStaff, id.String()+"@x.vn", id.String()+"@x.vn", nil,
		"Tên", "hash-mat-khau", status, 1, now, now)
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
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
