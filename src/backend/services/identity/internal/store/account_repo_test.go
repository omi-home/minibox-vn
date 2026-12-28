package store_test

import (
	"context"
	"errors"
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
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"

	"uuid"
)

// setup dựng database đã migrate và pool của role identity_app.
func setup(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork) {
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
	cfg, err := pgxpool.ParseConfig(db.AppURL("identity"))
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

func newAccount(t *testing.T, email string) *domain.Account {
	t.Helper()
	norm, err := domain.NormalizeEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	return domain.NewAccount(uuid.NewV7(), domain.KindStaff, email, norm, "Tên", time.Now().UTC().Truncate(time.Microsecond))
}

func wantKind(t *testing.T, err error, kind apperr.Kind, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != kind || ae.Code != code {
		t.Fatalf("cần lỗi %s/%d, nhận %v", code, kind, err)
	}
}

func TestAccountRoundTrip(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "Chu@Shop.vn")
	if err := a.Activate("hash-mat-khau", a.UpdatedAt().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	tok := domain.NewActivationToken(uuid.NewV7(), a.ID(), domain.HashSecret("bi-mat"), a.CreatedAt())
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Add(ctx, a); err != nil {
			return err
		}
		return repo.AddActivation(ctx, tok)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		for _, id := range []string{a.EmailNormalized()} {
			got, err := repo.ByIdentifier(ctx, id)
			if err != nil {
				return err
			}
			if *got != *a {
				t.Errorf("ByIdentifier = %+v, cần %+v", got, a)
			}
		}
		got, err := repo.ByID(ctx, a.ID())
		if err != nil {
			return err
		}
		if *got != *a {
			t.Errorf("ByID = %+v, cần %+v", got, a)
		}
		staff, err := repo.Staff(ctx)
		if err != nil || staff == nil || staff.ID() != a.ID() {
			t.Errorf("Staff = %v, %v", staff, err)
		}
		gt, err := repo.ActivationForUpdate(ctx, tok.TokenHash())
		if err != nil {
			return err
		}
		if gt.ID() != tok.ID() || gt.AccountID() != a.ID() || string(gt.TokenHash()) != string(tok.TokenHash()) ||
			!gt.ExpiresAt().Equal(tok.ExpiresAt()) || gt.UsedAt() != nil {
			t.Errorf("token = %+v, cần %+v", gt, tok)
		}
		if err := gt.Use(a.CreatedAt().Add(time.Hour)); err != nil {
			return err
		}
		return repo.SaveActivation(ctx, gt)
	})
	if err != nil {
		t.Fatal(err)
	}
	var notFound []error
	err = u.Do(ctx, func(ctx context.Context) error {
		gt, err := repo.ActivationForUpdate(ctx, tok.TokenHash())
		if err != nil || gt.UsedAt() == nil {
			t.Errorf("token đã dùng: %v, %v", gt, err)
		}
		if err := repo.DeleteActivations(ctx, a.ID()); err != nil {
			return err
		}
		_, err = repo.ActivationForUpdate(ctx, tok.TokenHash())
		notFound = append(notFound, err)
		_, err = repo.ByID(ctx, uuid.NewV7())
		notFound = append(notFound, err)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, nfErr := range notFound {
		wantKind(t, nfErr, apperr.NotFound, "not_found")
	}
}

func TestAccountStaffEmpty(t *testing.T) {
	pool, u := setup(t)
	err := u.Do(context.Background(), func(ctx context.Context) error {
		a, err := store.NewAccountRepo(pool).Staff(ctx)
		if a != nil || err != nil {
			t.Errorf("Staff = %v, %v; cần nil, nil", a, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAccountUpdateOptimisticLock(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "a@x.vn")
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	stale := newAccount(t, "a@x.vn")
	*stale = *a
	a.SetPasswordHash("moi", a.UpdatedAt().Add(time.Second))
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := repo.Update(ctx, a); err != nil {
			return err
		}
		if a.Version() != 2 {
			t.Errorf("version = %d, cần 2", a.Version())
		}
		return repo.Update(ctx, a) // cùng đối tượng, vẫn đúng version
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error { return repo.Update(ctx, stale) })
	wantKind(t, err, apperr.Conflict, "conflict")
}

func TestAccountDuplicateEmailConflict(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	dup := newAccount(t, "Dup@X.vn")
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, dup) }); err != nil {
		t.Fatal(err)
	}
	dup2 := newAccount(t, "dup@x.VN")
	err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, dup2) })
	wantKind(t, err, apperr.Conflict, "conflict")
}

func TestLockOwnerCreationBlocksSecondTx(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- u.Do(ctx, func(ctx context.Context) error {
			if err := repo.LockOwnerCreation(ctx); err != nil {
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
	acquired := make(chan error, 1)
	go func() {
		acquired <- u.Do(ctx, func(ctx context.Context) error { return repo.LockOwnerCreation(ctx) })
	}()
	select {
	case err := <-acquired:
		t.Fatalf("transaction thứ hai không được chờ: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	free()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transaction thứ hai không được mở khóa")
	}
}

func TestAccountUsername(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "u@x.vn")
	name := "chu.shop"
	a = domain.RestoreAccount(a.ID(), a.Kind(), a.Email(), a.EmailNormalized(), &name, a.DisplayName(),
		"", a.Status(), a.Version(), a.CreatedAt(), a.UpdatedAt())
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}
	err := u.Do(ctx, func(ctx context.Context) error {
		for name, get := range map[string]func() (*domain.Account, error){
			"ByID":         func() (*domain.Account, error) { return repo.ByID(ctx, a.ID()) },
			"ByIdentifier": func() (*domain.Account, error) { return repo.ByIdentifier(ctx, "chu.shop") },
		} {
			got, err := get()
			if err != nil {
				return err
			}
			if got.Username() == nil || *got.Username() != "chu.shop" {
				t.Errorf("%s: username = %v, muốn chu.shop", name, got.Username())
			}
			if got.ID() != a.ID() {
				t.Errorf("%s: sai tài khoản", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAccountForUpdate kiểm: không có tài khoản trả NotFound; một transaction giữ
// ForUpdate thì Update ở transaction khác phải chờ tới khi transaction đầu kết thúc,
// nhưng chèn dòng tham chiếu tới tài khoản (kiểm khóa ngoại FOR KEY SHARE) vẫn được.
// FOR NO KEY UPDATE chặn được Update và ForUpdate khác mà không chặn kiểm khóa ngoại.
func TestAccountForUpdate(t *testing.T) {
	pool, u := setup(t)
	repo := store.NewAccountRepo(pool)
	ctx := context.Background()
	a := newAccount(t, "lock@x.vn")
	if err := a.Activate("hash-mat-khau", a.UpdatedAt().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := u.Do(ctx, func(ctx context.Context) error { return repo.Add(ctx, a) }); err != nil {
		t.Fatal(err)
	}

	err := u.Do(ctx, func(ctx context.Context) error {
		_, err := repo.ForUpdate(ctx, uuid.NewV7())
		return err
	})
	wantKind(t, err, apperr.NotFound, "not_found")

	// Transaction giữ khóa dòng tài khoản tới khi release được gọi; t.Cleanup nhả
	// khóa bằng sync.Once như holdOwnerLock để test hỏng không bị treo.
	held, unlock, doneSignal := make(chan struct{}), make(chan struct{}), make(chan struct{})
	doneCh := make(chan error, 1)
	go func() {
		defer close(doneSignal)
		doneCh <- u.Do(ctx, func(ctx context.Context) error {
			got, err := repo.ForUpdate(ctx, a.ID())
			if err != nil {
				return err
			}
			if *got != *a {
				t.Errorf("ForUpdate = %+v, cần %+v", got, a)
			}
			close(held)
			<-unlock
			return nil
		})
	}()
	<-held
	var once sync.Once
	release := func() { once.Do(func() { close(unlock); <-doneSignal }) }
	t.Cleanup(release)

	changed := &domain.Account{}
	*changed = *a
	changed.SetPasswordHash("hash-moi", changed.UpdatedAt().Add(time.Minute))
	updated := make(chan error, 1)
	go func() {
		updated <- u.Do(ctx, func(ctx context.Context) error { return repo.Update(ctx, changed) })
	}()
	// Đã có phiên chờ khóa là Update đang bị chặn bởi khóa dòng, không cần hẹn giờ.
	waitForLockWaiter(t, pool)
	select {
	case err := <-updated:
		t.Fatalf("Update không được hoàn thành khi đang giữ khóa dòng: %v", err)
	default:
	}

	// Chèn dòng tham chiếu tới tài khoản trong transaction khác phải không bị chặn
	// bởi FOR NO KEY UPDATE (kiểm khóa ngoại dùng FOR KEY SHARE).
	cred := newTOTPCredential(a.ID(), []byte("12345678901234567890"), a.CreatedAt())
	mfaRepo, _ := mustMFARepo(t)
	inserted := make(chan error, 1)
	go func() {
		inserted <- u.Do(ctx, func(ctx context.Context) error {
			return mfaRepo.AddIfAbsent(ctx, cred)
		})
	}()
	select {
	case err := <-inserted:
		if err != nil {
			t.Fatalf("chèn totp_credential khi đang giữ ForUpdate: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("chèn dòng tham chiếu bị chặn bởi ForUpdate (FOR NO KEY UPDATE phải không chặn)")
	}
	release()
	if err := <-doneCh; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-updated:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Update không được mở khóa sau khi transaction giữ khóa kết thúc")
	}
}
