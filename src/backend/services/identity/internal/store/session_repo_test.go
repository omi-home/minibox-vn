package store_test

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/testwait"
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

	var methods []string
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
		methods = got.Methods()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(methods, []string{"pwd"}) {
		t.Fatalf("phiên mới Methods() = %v, cần [pwd]", methods)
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
		want := domain.RestoreSession(s.ID(), s.AccountID(), at, s.LastRefreshedAt(),
			s.ExpiresAt(), nil, s.CreatedAt(), at, []string{"pwd", "mfa"})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("phiên đọc lại %+v, cần %+v", got, want)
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
		if used || !reflect.DeepEqual(got, s) {
			t.Errorf("ForUpdate = %+v, used=%v; cần %+v, false", got, used, s)
		}
		if err := got.Refresh(now.Add(time.Minute)); err != nil {
			return err
		}
		return sessions.Rotate(ctx, got, h1, h2)
	})
	if err != nil {
		t.Fatal(err)
	}
	var notFoundErr error
	err = u.Do(ctx, func(ctx context.Context) error {
		old, used, err := sessions.ForUpdate(ctx, h1)
		if err != nil || !used {
			t.Errorf("token cũ: used=%v err=%v", used, err)
		}
		cur, used, err := sessions.ForUpdate(ctx, h2)
		if err != nil || used {
			t.Errorf("token mới: used=%v err=%v", used, err)
		}
		want := domain.RestoreSession(s.ID(), s.AccountID(), s.AuthenticatedAt(), now.Add(time.Minute),
			s.ExpiresAt(), nil, s.CreatedAt(), now.Add(time.Minute), s.Methods())
		if !reflect.DeepEqual(cur, want) {
			t.Errorf("phiên mới %+v, cần %+v", cur, want)
		}
		if !reflect.DeepEqual(old, cur) {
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
		_, _, notFoundErr = sessions.ForUpdate(ctx, []byte("khong-co"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, notFoundErr, apperr.NotFound, "not_found")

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
	free := sync.OnceFunc(func() { close(release) })
	defer free()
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
	free()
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
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	waitForLockWaiter(t, pool)
	free()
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

func TestSessionRevokeAll(t *testing.T) {
	pool, u := setup(t)
	accounts, sessions := store.NewAccountRepo(pool), store.NewSessionRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "a-revoke@x.vn")
	b := newAccount(t, "b-revoke@x.vn")
	now := a.CreatedAt()
	s1 := domain.NewSession(uuid.NewV7(), a.ID(), now)
	s2 := domain.NewSession(uuid.NewV7(), a.ID(), now)
	sb := domain.NewSession(uuid.NewV7(), b.ID(), now)
	_, h1 := domain.NewSecret()
	_, h2 := domain.NewSecret()
	_, hb := domain.NewSecret()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := accounts.Add(ctx, b); err != nil {
			return err
		}
		if err := sessions.Add(ctx, s1, h1); err != nil {
			return err
		}
		if err := sessions.Add(ctx, s2, h2); err != nil {
			return err
		}
		return sessions.Add(ctx, sb, hb)
	})
	if err != nil {
		t.Fatal(err)
	}

	revokedAt := now.Add(time.Minute)
	err = u.Do(ctx, func(ctx context.Context) error {
		return sessions.RevokeAll(ctx, a.ID(), nil, revokedAt)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		for _, h := range [][]byte{h1, h2} {
			got, _, err := sessions.ForUpdate(ctx, h)
			if err != nil {
				return err
			}
			if got.RevokedAt() == nil || !got.RevokedAt().Equal(revokedAt) {
				t.Errorf("phiên của A: RevokedAt = %v, cần %v", got.RevokedAt(), revokedAt)
			}
		}
		got, _, err := sessions.ForUpdate(ctx, hb)
		if err != nil {
			return err
		}
		if got.RevokedAt() != nil {
			t.Errorf("phiên của B bị thu hồi: RevokedAt = %v, cần nil", got.RevokedAt())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// except giữ đúng phiên đó, các phiên khác của A bị thu hồi.
	_, h3 := domain.NewSecret()
	_, h4 := domain.NewSecret()
	s3 := domain.NewSession(uuid.NewV7(), a.ID(), now)
	s4 := domain.NewSession(uuid.NewV7(), a.ID(), now)
	err = u.Do(ctx, func(ctx context.Context) error {
		if err := sessions.Add(ctx, s3, h3); err != nil {
			return err
		}
		return sessions.Add(ctx, s4, h4)
	})
	if err != nil {
		t.Fatal(err)
	}
	revokedAt2 := now.Add(2 * time.Minute)
	except3 := s3.ID()
	err = u.Do(ctx, func(ctx context.Context) error {
		return sessions.RevokeAll(ctx, a.ID(), &except3, revokedAt2)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		kept, _, err := sessions.ForUpdate(ctx, h3)
		if err != nil {
			return err
		}
		if kept.RevokedAt() != nil {
			t.Errorf("phiên except bị thu hồi: RevokedAt = %v, cần nil", kept.RevokedAt())
		}
		other, _, err := sessions.ForUpdate(ctx, h4)
		if err != nil {
			return err
		}
		if other.RevokedAt() == nil || !other.RevokedAt().Equal(revokedAt2) {
			t.Errorf("phiên không except: RevokedAt = %v, cần %v", other.RevokedAt(), revokedAt2)
		}
		// phiên đã thu hồi giữ thời điểm cũ, không bị ghi đè.
		old, _, err := sessions.ForUpdate(ctx, h1)
		if err != nil {
			return err
		}
		if old.RevokedAt() == nil || !old.RevokedAt().Equal(revokedAt) {
			t.Errorf("phiên đã thu hồi: RevokedAt = %v, cần giữ %v", old.RevokedAt(), revokedAt)
		}
		// phiên của B vẫn còn hiệu lực.
		gotB, _, err := sessions.ForUpdate(ctx, hb)
		if err != nil {
			return err
		}
		if gotB.RevokedAt() != nil {
			t.Errorf("phiên của B bị thu hồi ở lượt hai: RevokedAt = %v, cần nil", gotB.RevokedAt())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// waitForLockWaiter chờ đến khi có một kết nối của database này đang chờ khóa hàng.
func waitForLockWaiter(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	testwait.Until(t, 5*time.Second, "có transaction chờ khóa", func() bool {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			t.Fatalf("%v", err)
		}
		return n > 0
	})
}
