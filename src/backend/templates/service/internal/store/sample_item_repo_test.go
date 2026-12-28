package store_test

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/apperr"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/domain"
	"minibox/templates/service/internal/store"
)

// setup dựng database đã migrate schema sample và pool của role sample_app.
func setup(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork) {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatalf("migrate sample: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, uow.New(pool)
}

func newItem(t *testing.T, name string) *domain.SampleItem {
	t.Helper()
	item, err := domain.NewSampleItem(uuid.NewV7(), name, time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC).Truncate(time.Microsecond))
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestSampleItemRepoRoundTrip thêm mặt hàng mẫu rồi đọc lại đúng nội dung,
// kể cả tên có dấu và thời điểm.
func TestSampleItemRepoRoundTrip(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewSampleItemRepo(pool)
	ctx := context.Background()
	a := newItem(t, "Hộp Ánh")
	b := newItem(t, "Thùng Đức")
	if err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Add(ctx, a); err != nil {
			return err
		}
		return repo.Add(ctx, b)
	}); err != nil {
		t.Fatal(err)
	}
	var gotA, gotB *domain.SampleItem
	if err := u.Do(ctx, func(ctx context.Context) error {
		var err error
		gotA, err = repo.ByID(ctx, a.ID())
		if err != nil {
			return err
		}
		gotB, err = repo.ByID(ctx, b.ID())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if gotA.Name() != "Hộp Ánh" || gotA.ID() != a.ID() || gotA.Version() != 1 ||
		!gotA.CreatedAt().Equal(a.CreatedAt()) || !gotA.UpdatedAt().Equal(a.UpdatedAt()) {
		t.Errorf("ByID(a) = %+v, cần %+v", gotA, a)
	}
	if gotB.Name() != "Thùng Đức" || gotB.ID() != b.ID() {
		t.Errorf("ByID(b) = %+v, cần tên Thùng Đức id %v", gotB, b.ID())
	}
}

// TestSampleItemRepoAddTrungIDConflict kiểm Add hai lần cùng id trả
// Conflict/conflict, bảng còn đúng một dòng với tên của lần đầu.
func TestSampleItemRepoAddTrungIDConflict(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewSampleItemRepo(pool)
	ctx := context.Background()
	id := uuid.NewV7()
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC).Truncate(time.Microsecond)
	first, err := domain.NewSampleItem(id, "Hộp Ánh", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := domain.NewSampleItem(id, "Thùng Đức", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, first) }); err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, second) })
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "conflict" || ae.Kind != apperr.Conflict {
		t.Fatalf("Add trùng id = %v, muốn conflict/%d", err, apperr.Conflict)
	}
	var got *domain.SampleItem
	if err := u.Do(ctx, func(ctx context.Context) error {
		var gerr error
		got, gerr = repo.ByID(ctx, id)
		return gerr
	}); err != nil {
		t.Fatal(err)
	}
	if got.Name() != "Hộp Ánh" {
		t.Errorf("dòng còn lại có tên %q, muốn tên lần đầu %q", got.Name(), "Hộp Ánh")
	}
	var n int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sample_item WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("bảng còn %d dòng với id đó, muốn đúng 1", n)
	}
}

// TestSampleItemRepoRollbackKhongCon kiểm transaction bị rollback thì không
// còn mặt hàng mẫu nào và đọc lại trả NotFound.
func TestSampleItemRepoRollbackKhongCon(t *testing.T) {
	_, u := setup(t)
	repo := store.NewSampleItemRepo(nil)
	ctx := context.Background()
	a := newItem(t, "Hộp Ánh")
	boom := errors.New("boom")
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Add(ctx, a); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn boom", err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		_, err := repo.ByID(ctx, a.ID())
		return err
	})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "not_found" || ae.Kind != apperr.NotFound {
		t.Fatalf("ByID sau rollback = %v, muốn not_found", err)
	}
}
