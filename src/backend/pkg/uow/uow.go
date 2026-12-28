// Package uow chạy một đơn vị công việc trong một transaction PostgreSQL.
package uow

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNestedFailed báo một Do lồng đã thất bại nên transaction chung không được commit.
var ErrNestedFailed = errors.New("uow: một Do lồng đã thất bại, transaction bị hủy")

type ctxKey struct{}

type state struct {
	tx     pgx.Tx
	failed bool
}

// UnitOfWork chạy các hàm trong cùng một transaction.
type UnitOfWork struct {
	pool *pgxpool.Pool
}

// New tạo UnitOfWork trên pool.
func New(pool *pgxpool.Pool) *UnitOfWork {
	return &UnitOfWork{pool: pool}
}

// Do chạy fn trong một transaction: commit khi fn trả nil, rollback khi fn trả
// lỗi hoặc panic (panic được ném lại). Do lồng trong Do khác dùng chung
// transaction; lỗi hoặc panic của Do lồng làm Do ngoài rollback dù fn ngoài có nuốt chúng.
func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if s, ok := ctx.Value(ctxKey{}).(*state); ok {
		done := false
		defer func() {
			if !done { // fn trả lỗi hoặc panic
				s.failed = true
			}
		}()
		if err := fn(ctx); err != nil {
			return err
		}
		done = true
		return nil
	}

	tx, err := u.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("uow: mở transaction: %w", err)
	}
	s := &state{tx: tx}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
			panic(r)
		}
	}()

	if err := fn(context.WithValue(ctx, ctxKey{}, s)); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return err
	}
	if s.failed {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return ErrNestedFailed
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("uow: commit: %w", err)
	}
	return nil
}

// Tx trả transaction của Do đang chạy; panic nếu gọi ngoài Do.
func Tx(ctx context.Context) pgx.Tx {
	s, ok := ctx.Value(ctxKey{}).(*state)
	if !ok {
		panic("uow.Tx: gọi ngoài uow.Do, không có transaction trong context")
	}
	return s.tx
}
