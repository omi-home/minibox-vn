package idempotency

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"uuid"
)

// remainingKeys trả request_key của mọi dòng idempotency_key còn lại, đã sắp
// xếp theo thứ tự của PostgreSQL, để test so đúng khóa còn sống.
func (e *env) remainingKeys(t *testing.T) []uuid.UUID {
	t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT request_key FROM idempotency_key ORDER BY request_key`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// insertKey chèn một dòng khóa của anh với created_at cách now() theo age.
func (e *env) insertKey(t *testing.T, key uuid.UUID, age time.Duration) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO idempotency_key
		(id, account_id, request_key, request_hash, created_at, updated_at)
		VALUES ($1, $2, $3, $4, now() - $5::text::interval, now() - $5::text::interval)`,
		uuid.NewV7(), e.anh, key, []byte{1}, age.String()); err != nil {
		t.Fatal(err)
	}
}

// TestPurgeDeletesExpiredKeys kiểm Purge xóa dòng 25 giờ và giữ dòng 23 giờ.
func TestPurgeDeletesExpiredKeys(t *testing.T) {
	e := setup(t)
	oldKey, freshKey := uuid.NewV7(), uuid.NewV7()
	e.insertKey(t, oldKey, 25*time.Hour)
	e.insertKey(t, freshKey, 23*time.Hour)
	if got := e.remainingKeys(t); !slices.Equal(got, []uuid.UUID{oldKey, freshKey}) &&
		!slices.Equal(got, []uuid.UUID{freshKey, oldKey}) {
		t.Fatalf("trước Purge: request_key = %v, muốn cả hai khóa %v %v", got, oldKey, freshKey)
	}

	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	if err := e.store.Purge(ctx); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	if got := e.remainingKeys(t); !slices.Equal(got, []uuid.UUID{freshKey}) {
		t.Errorf("sau Purge: request_key = %v, muốn đúng khóa 23 giờ %v", got, freshKey)
	}
}

// TestPurgeErrorKeepsRows kiểm câu xóa lỗi thì Purge trả lỗi và không xóa gì.
func TestPurgeErrorKeepsRows(t *testing.T) {
	e := setup(t)
	oldKey := uuid.NewV7()
	e.insertKey(t, oldKey, 25*time.Hour)

	e.fault.sql = purgeKey
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	err := e.store.Purge(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Purge err = %v, muốn lỗi của câu SQL", err)
	}
	if got := e.remainingKeys(t); !slices.Equal(got, []uuid.UUID{oldKey}) {
		t.Fatalf("Purge lỗi mà request_key = %v, muốn giữ %v", got, oldKey)
	}

	e.fault.sql = ""
	if err := e.store.Purge(ctx); err != nil {
		t.Fatalf("Purge lại: %v", err)
	}
	if got := e.remainingKeys(t); len(got) != 0 {
		t.Errorf("Purge lại: request_key = %v, muốn rỗng", got)
	}
}
