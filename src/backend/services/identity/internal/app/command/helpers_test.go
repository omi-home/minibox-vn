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

// wantErr kiểm err là lỗi nghiệp vụ có kind và code cho trước.
func wantErr(t *testing.T, err error, kind apperr.Kind, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != kind || ae.Code != code {
		t.Fatalf("cần lỗi kind=%d code=%s, nhận %v", kind, code, err)
	}
}

// wantEnrollCode là tên cũ của wantErr, giữ làm alias cho các test MFA ngoài phạm vi gom.
func wantEnrollCode(t *testing.T, err error, kind apperr.Kind, code string) {
	wantErr(t, err, kind, code)
}

// wantCode kiểm err là lỗi nghiệp vụ có code cho trước, không kiểm kind.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("cần lỗi %s, nhận %v", code, err)
	}
}

// apperrOf trả code và kind của lỗi nghiệp vụ; dùng khi test cần đếm theo mã thay vì dừng ngay.
// Nó nằm ở helper dùng chung để các file ngoài helpers vẫn đọc được khi đếm kết quả song song.
func apperrOf(err error) (string, apperr.Kind, bool) {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		return "", 0, false
	}
	return ae.Code, ae.Kind, true
}

// equalStrings so hai danh sách chuỗi; giữ ở helper để các test ngoài phạm vi gom vẫn biên dịch
// sau khi create_staff chuyển sang slices.Equal cho phần của nó.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// waitLockWaiter chờ đến khi có một kết nối của database đang chờ khóa hàng.
// Poll bằng pg_stat_activity là nhịp hỏi; đồng bộ thật nằm ở trạng thái chờ khóa của PostgreSQL.
func waitLockWaiter(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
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
	t.Fatal("không có transaction nào chờ khóa hàng")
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
// Lấy grants ra ngoài closure rồi mới kiểm, để không gọi t.Fatal trong transaction.
func (e *env) wantOwnerGrant(t *testing.T, emailNorm string) {
	t.Helper()
	var grants []domain.Grant
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		a, err := e.accounts.ByIdentifier(ctx, emailNorm)
		if err != nil {
			return err
		}
		grants, err = e.assignments.Grants(ctx, a.ID())
		return err
	})
	if err != nil {
		t.Fatal(err)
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
}
