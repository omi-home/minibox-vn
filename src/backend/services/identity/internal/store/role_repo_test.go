package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// TestRoleRepoAll bắt lỗi All trả thiếu vai trò, sai thứ tự theo position,
// trộn quyền giữa các vai trò, hoặc chạy quá hai câu SQL cho 9 vai trò seed (mỗi vai trò một câu).
func TestRoleRepoAll(t *testing.T) {
	pool, _ := setup(t)
	repo := store.NewRoleRepo()

	// Đếm số truy vấn pgx của chính All, trừ BEGIN/COMMIT của uow.Do bằng một
	// transaction rỗng làm mốc; kết quả vai trò lấy ra cùng lần chạy này.
	count := func(run func(ctx context.Context) error) int {
		counter := &counterTracer{}
		cfg, err := pgxpool.ParseConfig(mustAppURL(t, pool))
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.Tracer = counter
		traced, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer traced.Close()
		if err := uow.New(traced).Do(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		return counter.n
	}
	baseline := count(func(context.Context) error { return nil })

	var roles []*domain.Role
	n := count(func(ctx context.Context) error {
		var err error
		roles, err = repo.All(ctx)
		return err
	})
	if got, want := n-baseline, 2; got != want {
		t.Fatalf("All chạy %d câu SQL, cần đúng %d (mọi vai trò bằng hai câu)", got, want)
	}

	wantCodes := []string{"owner", "sales", "production", "warehouse", "qc", "purchasing", "finance", "content", "technical"}
	if len(roles) != len(wantCodes) {
		t.Fatalf("số vai trò = %d, cần %d", len(roles), len(wantCodes))
	}
	for i, want := range wantCodes {
		if roles[i].Code() != want {
			t.Errorf("vai trò thứ %d = %q, cần %q", i+1, roles[i].Code(), want)
		}
		if roles[i].Version() != 1 {
			t.Errorf("vai trò %s version = %d, cần 1", want, roles[i].Version())
		}
	}
	// Chủ shop có đủ 6 quyền; kỹ thuật có 2 quyền seed; các vai trò khác chưa có quyền.
	if got := roles[0].Permissions(); !slices.Equal(got, domain.Permissions()) {
		t.Errorf("owner quyền = %v, cần đủ %v", got, domain.Permissions())
	}
	if roles[0].Name() != "Chủ shop" || roles[0].Description() == "" || roles[0].Limitation() == "" {
		t.Errorf("owner thông tin không khớp seed: %+v", roles[0])
	}
	if got := roles[7].Permissions(); len(got) != 0 {
		t.Errorf("content quyền = %v, cần rỗng (sai vai trò sẽ lẫn quyền technical)", got)
	}
	if got := roles[8].Permissions(); !slices.Equal(got, []string{domain.PermStaffRead, domain.PermAuditRead}) {
		t.Errorf("technical quyền = %v, cần [staff.read audit.read]", got)
	}
	for _, r := range roles[1:8] {
		if got := r.Permissions(); len(got) != 0 {
			t.Errorf("vai trò %s quyền = %v, cần rỗng", r.Code(), got)
		}
	}
}

// TestRoleRepoSave bắt lỗi Save không thay đúng tập quyền, hoặc không tăng
// version đúng một bậc.
func TestRoleRepoSave(t *testing.T) {
	_, u := setup(t)
	repo := store.NewRoleRepo()
	ctx := context.Background()
	later := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	later2 := later.Add(time.Hour)

	var role *domain.Role
	err := u.Do(ctx, func(ctx context.Context) error {
		r, err := repo.ForUpdate(ctx, "sales")
		if err != nil {
			return err
		}
		role = r
		if err := r.SetPermissions([]string{domain.PermAuditRead, domain.PermStaffRead}, later); err != nil {
			return err
		}
		return repo.Save(ctx, r)
	})
	if err != nil {
		t.Fatal(err)
	}
	if role.Version() != 2 {
		t.Fatalf("version sau Save = %d, cần tăng 1 thành 2", role.Version())
	}
	wantPerms := []string{domain.PermStaffRead, domain.PermAuditRead}
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, "sales")
		if err != nil {
			return err
		}
		if got := got.Permissions(); !slices.Equal(got, wantPerms) {
			t.Errorf("quyền đọc lại = %v, cần %v", got, wantPerms)
		}
		if got.Version() != 2 || !got.UpdatedAt().Equal(later) {
			t.Errorf("version/updated_at = %d/%v, cần 2/%v", got.Version(), got.UpdatedAt(), later)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Lưu tập rỗng hợp lệ: mọi quyền bị xóa và version tăng thêm một bậc.
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, "sales")
		if err != nil {
			return err
		}
		if err := got.SetPermissions(nil, later2); err != nil {
			return err
		}
		return repo.Save(ctx, got)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, "sales")
		if err != nil {
			return err
		}
		if perms := got.Permissions(); len(perms) != 0 {
			t.Errorf("quyền sau Save rỗng = %v, cần rỗng", perms)
		}
		if got.Version() != 3 || !got.UpdatedAt().Equal(later2) {
			t.Errorf("version/updated_at = %d/%v, cần 3/%v", got.Version(), got.UpdatedAt(), later2)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRoleRepoSaveStaleVersion bắt lỗi Save bằng version cũ ghi đè quyền mới
// thay vì trả Conflict và giữ nguyên quyền hiện tại.
func TestRoleRepoSaveStaleVersion(t *testing.T) {
	_, u := setup(t)
	repo := store.NewRoleRepo()
	ctx := context.Background()
	later := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)

	var first *domain.Role
	err := u.Do(ctx, func(ctx context.Context) error {
		r, err := repo.ForUpdate(ctx, "warehouse")
		if err != nil {
			return err
		}
		first = r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	staleCopy := *first
	stale := &staleCopy

	if err := first.SetPermissions([]string{domain.PermStaffRead, domain.PermRoleRead}, later); err != nil {
		t.Fatal(err)
	}
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Save(ctx, first) }); err != nil {
		t.Fatal(err)
	}

	if err := stale.SetPermissions([]string{domain.PermAuditRead}, later.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error { return repo.Save(ctx, stale) })
	wantKind(t, err, apperr.Conflict, "conflict")
	if stale.Version() != 1 {
		t.Fatalf("Save lỗi không được đổi version của stale: %d", stale.Version())
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, "warehouse")
		if err != nil {
			return err
		}
		want := []string{domain.PermStaffRead, domain.PermRoleRead}
		if perms := got.Permissions(); !slices.Equal(perms, want) {
			t.Errorf("quyền sau Save cũ = %v, cần giữ %v", perms, want)
		}
		if got.Version() != 2 {
			t.Errorf("version = %d, cần 2", got.Version())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRoleRepoForUpdateNotFound bắt lỗi ForUpdate mã lạ không trả NotFound.
func TestRoleRepoForUpdateNotFound(t *testing.T) {
	_, u := setup(t)
	repo := store.NewRoleRepo()
	var gotErr error
	err := u.Do(context.Background(), func(ctx context.Context) error {
		_, gotErr = repo.ForUpdate(ctx, "khong-co")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, gotErr, apperr.NotFound, "not_found")
}
