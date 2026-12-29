package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"minibox/templates/service/internal/store"
)

// TestKnownAccountRepoUpsert kiểm Save lưu đúng nội dung, lưu lại cùng id cập nhật kind và registered_at mà không thêm dòng.
func TestKnownAccountRepoUpsert(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewKnownAccountRepo(pool)
	ctx := context.Background()
	firstID := uuid.NewV7()
	secondID := uuid.NewV7()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	later := at.Add(2 * time.Hour)
	if err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Save(ctx, firstID, "staff", at); err != nil {
			return err
		}
		return repo.Save(ctx, secondID, "customer", later)
	}); err != nil {
		t.Fatal(err)
	}
	if err := u.Do(ctx, func(ctx context.Context) error {
		return repo.Save(ctx, firstID, "customer", later)
	}); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		id   uuid.UUID
		kind string
		at   time.Time
	}
	q, err := pool.Query(ctx, `SELECT id, kind, registered_at FROM known_account ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for q.Next() {
		var r struct {
			id   uuid.UUID
			kind string
			at   time.Time
		}
		if err := q.Scan(&r.id, &r.kind, &r.at); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	if err := q.Err(); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("known_account có %d dòng, muốn 2: %+v", len(rows), rows)
	}
	byID := map[uuid.UUID]struct {
		kind string
		at   time.Time
	}{}
	for _, r := range rows {
		byID[r.id] = struct {
			kind string
			at   time.Time
		}{r.kind, r.at}
	}
	if got := byID[firstID]; got.kind != "customer" || !got.at.Equal(later) {
		t.Errorf("dòng %s = %+v, muốn kind customer lúc %v sau khi cập nhật", firstID, got, later)
	}
	if got := byID[secondID]; got.kind != "customer" || !got.at.Equal(later) {
		t.Errorf("dòng %s = %+v, muốn kind customer lúc %v", secondID, got, later)
	}
}

// TestKnownAccountRepoRollbackKhongCon kiểm transaction bị rollback thì không còn tài khoản nào.
func TestKnownAccountRepoRollbackKhongCon(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewKnownAccountRepo(pool)
	ctx := context.Background()
	boom := errors.New("boom")
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Save(ctx, uuid.NewV7(), "staff", time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn boom", err)
	}
	var n int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM known_account`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("sau rollback còn %d dòng known_account, muốn 0", n)
	}
}
