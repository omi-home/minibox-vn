package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"

	"uuid"
)

func TestSessionMethodsRoundTrip(t *testing.T) {
	pool, u := setup(t)
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "m@x.vn")
	now := a.CreatedAt()
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
	_, h1 := domain.NewSecret()
	_, h2 := domain.NewSecret()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := sessions.Add(ctx, s, h1); err != nil {
			return err
		}
		got, _, err := sessions.ForUpdate(ctx, h1)
		if err != nil {
			return err
		}
		if methods := got.Methods(); !slices.Equal(methods, []string{"pwd"}) {
			t.Fatalf("phiên mới Methods() = %v, cần [pwd]", methods)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	at := now.Add(time.Minute)
	err = u.Do(ctx, func(ctx context.Context) error {
		got, _, err := sessions.ForUpdate(ctx, h1)
		if err != nil {
			return err
		}
		if err := got.ConfirmMFA(at); err != nil {
			return err
		}
		return sessions.Rotate(ctx, got, h1, h2)
	})
	if err != nil {
		t.Fatal(err)
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		got, _, err := sessions.ForUpdate(ctx, h2)
		if err != nil {
			return err
		}
		if !got.AuthenticatedAt().Equal(at) {
			t.Errorf("AuthenticatedAt = %v, cần %v", got.AuthenticatedAt(), at)
		}
		if methods := got.Methods(); !slices.Equal(methods, []string{"pwd", "mfa"}) {
			t.Errorf("Methods() = %v, cần [pwd mfa]", methods)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionRoundTripAndRotate(t *testing.T) {
	pool, u := setup(t)
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "s@x.vn")
	now := a.CreatedAt()
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
	plain1, h1 := domain.NewSecret()
	_, h2 := domain.NewSecret()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return sessions.Add(ctx, s, h1)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		got, used, err := sessions.ForUpdate(ctx, h1)
		if err != nil {
			return err
		}
		if used || got.ID() != s.ID() || got.AccountID() != s.AccountID() ||
			!got.AuthenticatedAt().Equal(s.AuthenticatedAt()) || !got.LastRefreshedAt().Equal(s.LastRefreshedAt()) ||
			!got.ExpiresAt().Equal(s.ExpiresAt()) || !slices.Equal(got.Methods(), s.Methods()) {
			t.Errorf("ForUpdate = %+v, used=%v; cần %v, false", got, used, s.ID())
		}
		if err := got.Refresh(now.Add(time.Minute)); err != nil {
			return err
		}
		return sessions.Rotate(ctx, got, h1, h2)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		old, used, err := sessions.ForUpdate(ctx, h1)
		if err != nil || !used {
			t.Errorf("token cũ: used=%v err=%v", used, err)
		}
		cur, used, err := sessions.ForUpdate(ctx, h2)
		if err != nil || used {
			t.Errorf("token mới: used=%v err=%v", used, err)
		}
		if old.ID() != cur.ID() || old.AccountID() != cur.AccountID() ||
			!old.AuthenticatedAt().Equal(cur.AuthenticatedAt()) || !old.ExpiresAt().Equal(cur.ExpiresAt()) ||
			!slices.Equal(old.Methods(), cur.Methods()) ||
			!cur.LastRefreshedAt().Equal(now.Add(time.Minute)) {
			t.Errorf("phiên cũ %+v khác mới %+v", old, cur)
		}
		cur.Revoke(now.Add(2 * time.Minute))
		if err := sessions.Save(ctx, cur); err != nil {
			return err
		}
		got, _, err := sessions.ForUpdate(ctx, h2)
		if err != nil || got.RevokedAt() == nil {
			t.Errorf("sau Save: %+v, %v", got, err)
		}
		_, _, err = sessions.ForUpdate(ctx, []byte("khong-co"))
		wantKind(t, err, apperr.NotFound, "not_found")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Bảng chỉ chứa băm, không chứa token dạng gốc.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM refresh_token WHERE token_hash = $1`, plain1).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("refresh_token chứa token dạng gốc")
	}
}

func TestSessionForUpdateBlocksSecondTx(t *testing.T) {
	pool, u := setup(t)
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "l@x.vn")
	s := domain.NewSession(uuid.NewV7(), a.ID(), a.CreatedAt())
	_, h := domain.NewSecret()
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return sessions.Add(ctx, s, h)
	})
	if err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- u.Do(ctx, func(ctx context.Context) error {
			if _, _, err := sessions.ForUpdate(ctx, h); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	second := make(chan error, 1)
	go func() {
		second <- u.Do(ctx, func(ctx context.Context) error {
			_, _, err := sessions.ForUpdate(ctx, h)
			return err
		})
	}()
	select {
	case err := <-second:
		t.Fatalf("transaction thứ hai không được chờ: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-second:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transaction thứ hai không được mở khóa")
	}
}

// Transaction chờ khóa của cùng token phải thấy used = true sau khi transaction trước đã xoay token.
func TestSessionForUpdateWaiterSeesRotatedToken(t *testing.T) {
	pool, u := setup(t)
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "w@x.vn")
	now := a.CreatedAt()
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
	_, h1 := domain.NewSecret()
	_, h2 := domain.NewSecret()
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return sessions.Add(ctx, s, h1)
	})
	if err != nil {
		t.Fatal(err)
	}

	held, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- u.Do(ctx, func(ctx context.Context) error {
			got, _, err := sessions.ForUpdate(ctx, h1)
			if err != nil {
				return err
			}
			close(held)
			<-release
			if err := got.Refresh(now.Add(time.Minute)); err != nil {
				return err
			}
			return sessions.Rotate(ctx, got, h1, h2)
		})
	}()
	<-held
	type result struct {
		used bool
		err  error
	}
	second := make(chan result, 1)
	go func() {
		var r result
		r.err = u.Do(ctx, func(ctx context.Context) error {
			_, used, err := sessions.ForUpdate(ctx, h1)
			r.used = used
			return err
		})
		second <- r
	}()
	waitForLockWaiter(t, pool)
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-second:
		if r.err != nil || !r.used {
			t.Fatalf("transaction chờ khóa: used=%v err=%v; cần used=true", r.used, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transaction thứ hai không được mở khóa")
	}
}

// waitForLockWaiter chờ đến khi có một kết nối của database này đang chờ khóa hàng.
func waitForLockWaiter(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("không có transaction nào chờ khóa")
}
