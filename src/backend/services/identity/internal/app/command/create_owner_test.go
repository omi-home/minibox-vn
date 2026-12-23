package command_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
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
)

// fakeClock là đồng hồ giả, tiến bằng Advance.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// env gom các phụ thuộc thật trên một database đã migrate.
type env struct {
	pool        *pgxpool.Pool
	tx          *uow.UnitOfWork
	accounts    *store.AccountRepo
	assignments *store.AssignmentRepo
	hasher      *store.Argon2Hasher
	clock       *fakeClock
	create      *command.CreateOwner
	activate    *command.Activate
}

func setup(t *testing.T) *env {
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
	e := &env{
		pool:        pool,
		tx:          uow.New(pool),
		accounts:    store.NewAccountRepo(pool),
		assignments: store.NewAssignmentRepo(),
		hasher:      store.NewArgon2Hasher(),
		clock:       &fakeClock{now: time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)},
	}
	e.create = command.NewCreateOwner(e.tx, e.accounts, e.assignments, e.clock)
	e.activate = command.NewActivate(e.tx, e.accounts, e.hasher, e.clock)
	return e
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("cần lỗi %s, nhận %v", code, err)
	}
}

func (e *env) createOwner(t *testing.T, email string) string {
	t.Helper()
	out, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: email, DisplayName: "Chủ shop"})
	if err != nil {
		t.Fatalf("CreateOwner(%q): %v", email, err)
	}
	if out.ActivationToken == "" {
		t.Fatal("ActivationToken rỗng")
	}
	return out.ActivationToken
}

// countStaff đếm tài khoản staff bằng kết nối riêng, ngoài mọi transaction của use case.
func (e *env) countStaff(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM account WHERE kind = 'staff'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// wantOwnerGrant kiểm Grants của chủ shop đúng một phân công owner toàn hệ
// thống kèm đủ 6 quyền của vai trò Chủ shop, không thừa không thiếu.
func (e *env) wantOwnerGrant(t *testing.T, emailNorm string) {
	t.Helper()
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		a, err := e.accounts.ByIdentifier(ctx, emailNorm)
		if err != nil {
			return err
		}
		grants, err := e.assignments.Grants(ctx, a.ID())
		if err != nil {
			return err
		}
		if len(grants) != 1 {
			t.Fatalf("Grants = %+v, muốn đúng 1 phân công owner", grants)
		}
		g := grants[0]
		if g.RoleCode != domain.OwnerRole || g.RoleName != "Chủ shop" || len(g.Farms) != 0 || len(g.Warehouses) != 0 {
			t.Fatalf("phân công = %+v, muốn owner toàn hệ thống", g)
		}
		if !slices.Equal(g.Permissions, domain.Permissions()) {
			t.Fatalf("quyền = %v, muốn đủ 6 quyền của chủ shop %v", g.Permissions, domain.Permissions())
		}
		if !domain.IsOwner(grants) {
			t.Fatalf("IsOwner = false với Grants %+v", grants)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

const strongPassword = "ngựa-vằn-ăn-cỏ-2026"

func TestCreateOwnerCreatesPendingStaff(t *testing.T) {
	e := setup(t)
	e.createOwner(t, " Chu@Minibox.VN ")
	var a *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind() != domain.KindStaff || a.Status() != domain.StatusPending || a.DisplayName() != "Chủ shop" ||
		a.Email() != "Chu@Minibox.VN" || a.PasswordHash() != "" {
		t.Fatalf("tài khoản = %+v", a)
	}
	e.wantOwnerGrant(t, "chu@minibox.vn")
}

func TestCreateOwnerRejectsInvalidEmail(t *testing.T) {
	e := setup(t)
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khong-co-a-cong", DisplayName: "X"})
	wantCode(t, err, "email_invalid")
	if n := e.countStaff(t); n != 0 {
		t.Fatalf("staff = %d, muốn 0", n)
	}
}

func TestCreateOwnerRerunSameEmailReplacesLink(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	oldToken := e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(time.Minute)
	newToken := e.createOwner(t, "CHU@minibox.vn")
	if newToken == oldToken {
		t.Fatal("chạy lại phải cấp link mới")
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
	// Chạy lại khi còn pending không tạo phân công trùng: vẫn đúng một owner.
	e.wantOwnerGrant(t, "chu@minibox.vn")
	err := e.activate.Handle(ctx, command.ActivateInput{Token: oldToken, Password: strongPassword})
	wantCode(t, err, "activation_link_invalid")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: newToken, Password: strongPassword}); err != nil {
		t.Fatalf("link mới phải dùng được: %v", err)
	}
}

func TestCreateOwnerOtherEmailIsRejected(t *testing.T) {
	e := setup(t)
	e.createOwner(t, "chu@minibox.vn")
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khac@minibox.vn", DisplayName: "Khác"})
	wantCode(t, err, "owner_exists")
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
}

func TestCreateOwnerAfterActivationIsRejected(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := e.createOwner(t, "chu@minibox.vn")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	_, err := e.create.Handle(ctx, command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
	wantCode(t, err, "owner_exists")
}

func TestCreateOwnerConcurrentDifferentEmailsCreatesOne(t *testing.T) {
	e := setup(t)
	emails := []string{"mot@minibox.vn", "hai@minibox.vn"}
	errs := make([]error, len(emails))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, email := range emails {
		wg.Go(func() {
			<-start
			_, errs[i] = e.create.Handle(context.Background(), command.CreateOwnerInput{Email: email, DisplayName: "X"})
		})
	}
	close(start)
	wg.Wait()
	ok, exists := 0, 0
	for _, err := range errs {
		var ae *apperr.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ae) && ae.Code == "owner_exists":
			exists++
		default:
			t.Fatalf("lỗi không mong đợi: %v", err)
		}
	}
	if ok != 1 || exists != 1 {
		t.Fatalf("thành công %d, owner_exists %d; muốn 1 và 1", ok, exists)
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
}
