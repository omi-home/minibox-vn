package uow_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/uow"
)

func setup(t *testing.T) (*uow.UnitOfWork, *pgxpool.Pool) {
	t.Helper()
	db := pgtest.New(t)
	pool, err := pgxpool.New(context.Background(), db.AdminURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), "CREATE TABLE t (n int)"); err != nil {
		t.Fatal(err)
	}
	return uow.New(pool), pool
}

func count(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM t").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insert(ctx context.Context) error {
	_, err := uow.Tx(ctx).Exec(ctx, "INSERT INTO t VALUES (1)")
	return err
}

func TestDoCommit(t *testing.T) {
	u, pool := setup(t)
	if err := u.Do(context.Background(), insert); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

func TestDoRollbackOnError(t *testing.T) {
	u, pool := setup(t)
	boom := errors.New("boom")
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := insert(ctx); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := count(t, pool); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}

func TestDoRollbackOnPanic(t *testing.T) {
	u, pool := setup(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic phải được ném lại")
			}
		}()
		_ = u.Do(context.Background(), func(ctx context.Context) error {
			_ = insert(ctx)
			panic("boom")
		})
	}()
	if n := count(t, pool); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}

func TestNestedSharesTransaction(t *testing.T) {
	u, pool := setup(t)
	err := u.Do(context.Background(), func(ctx context.Context) error {
		outer := uow.Tx(ctx)
		return u.Do(ctx, func(ctx context.Context) error {
			if uow.Tx(ctx) != outer {
				t.Error("Do lồng phải dùng chung transaction")
			}
			return insert(ctx)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

func TestNestedErrorRollsBackAll(t *testing.T) {
	u, pool := setup(t)
	boom := errors.New("boom")
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := insert(ctx); err != nil {
			return err
		}
		return u.Do(ctx, func(ctx context.Context) error { return boom })
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := count(t, pool); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}

func TestNestedErrorSwallowedStillRollsBack(t *testing.T) {
	u, pool := setup(t)
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := insert(ctx); err != nil {
			return err
		}
		_ = u.Do(ctx, func(ctx context.Context) error { return errors.New("boom") })
		return nil
	})
	if err == nil {
		t.Fatal("Do ngoài phải báo lỗi khi Do trong đã thất bại")
	}
	if n := count(t, pool); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}

func TestTxOutsideDoPanics(t *testing.T) {
	defer func() {
		r := recover()
		msg, _ := r.(string)
		if !strings.Contains(msg, "uow.Tx") || !strings.Contains(msg, "uow.Do") {
			t.Fatalf("panic = %v", r)
		}
	}()
	uow.Tx(context.Background())
}

func TestNestedPanicRecoveredByOuterStillRollsBack(t *testing.T) {
	u, pool := setup(t)
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := insert(ctx); err != nil {
			return err
		}
		func() {
			defer func() { _ = recover() }()
			_ = u.Do(ctx, func(ctx context.Context) error { panic("boom") })
		}()
		return nil
	})
	if !errors.Is(err, uow.ErrNestedFailed) {
		t.Fatalf("err = %v, want ErrNestedFailed", err)
	}
	if n := count(t, pool); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
}
