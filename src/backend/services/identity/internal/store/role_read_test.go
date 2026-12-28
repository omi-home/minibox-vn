package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// seedRoleHolder tạo một nhân viên đang hoạt động với tên hiển thị cho trước,
// trả id để gán vai trò bằng AssignmentRepo trong transaction.
func seedRoleHolder(t *testing.T, pool *pgxpool.Pool, email, displayName string, now time.Time) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO account (id, kind, email, email_normalized, display_name, password_hash, status, version, created_at, updated_at)
		VALUES ($1, 'staff', $2, $2, $3, 'hash-mat-khau', 'active', 1, $4, $4)`, id, email, displayName, now)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// listRoles gọi Roles.List trong một transaction.
func listRoles(t *testing.T, u *uow.UnitOfWork) []query.RoleView {
	t.Helper()
	useCase := query.NewRoles(u, store.NewRoleReader())
	var got []query.RoleView
	err := u.Do(context.Background(), func(ctx context.Context) error {
		v, err := useCase.List(ctx)
		got = v
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// sameStrings báo cáo a và b chứa cùng tập chuỗi không trùng.
// Thứ tự phạm vi do DB quyết định khi đọc, test không ép thứ tự riêng.
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sortedA := append([]string(nil), a...)
	sortedB := append([]string(nil), b...)
	slices.Sort(sortedA)
	slices.Sort(sortedB)
	return slices.Equal(sortedA, sortedB)
}

// getRole gọi Roles.Get trong một transaction.
func getRole(t *testing.T, u *uow.UnitOfWork, code string) query.RoleView {
	t.Helper()
	useCase := query.NewRoles(u, store.NewRoleReader())
	var got query.RoleView
	err := u.Do(context.Background(), func(ctx context.Context) error {
		v, err := useCase.Get(ctx, code)
		got = v
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestRoleReadList bắt lỗi List trả thiếu vai trò, sai thứ tự theo position,
// sai HolderCount, hoặc kèm Holders thay vì để rỗng.
func TestRoleReadList(t *testing.T) {
	_, u := setup(t)
	roles := listRoles(t, u)
	wantCodes := []string{"owner", "sales", "production", "warehouse", "qc", "purchasing", "finance", "content", "technical"}
	if len(roles) != len(wantCodes) {
		t.Fatalf("List có %d vai trò, cần %d", len(roles), len(wantCodes))
	}
	for i, want := range wantCodes {
		if roles[i].Code != want {
			t.Errorf("vai trò thứ %d = %q, cần %q", i+1, roles[i].Code, want)
		}
		if roles[i].Version != 1 {
			t.Errorf("vai trò %s version = %d, cần 1", want, roles[i].Version)
		}
		if roles[i].Holders == nil || len(roles[i].Holders) != 0 {
			t.Errorf("vai trò %s Holders = %v, cần rỗng ở List", want, roles[i].Holders)
		}
		if roles[i].Permissions == nil {
			t.Errorf("vai trò %s Permissions = nil, cần danh sách rỗng", want)
		}
	}
	// DB sạch: chưa có phân công nào (seed chỉ giao owner khi đã có staff).
	for _, r := range roles {
		if r.HolderCount != 0 {
			t.Errorf("vai trò %s HolderCount = %d, cần 0", r.Code, r.HolderCount)
		}
	}
	// Chủ shop đủ 6 quyền theo danh mục; kỹ thuật có 2 quyền seed đã sắp.
	if !slices.Equal(roles[0].Permissions, domain.Permissions()) {
		t.Errorf("owner quyền = %v, cần đủ %v", roles[0].Permissions, domain.Permissions())
	}
	if roles[0].Name != "Chủ shop" || roles[0].Description == "" || roles[0].Limitation == "" {
		t.Errorf("owner thông tin không khớp seed: %+v", roles[0])
	}
	if got := roles[8].Permissions; !slices.Equal(got, []string{domain.PermStaffRead, domain.PermAuditRead}) {
		t.Errorf("technical quyền = %v, cần [staff.read audit.read] đã sắp", got)
	}
	for _, r := range roles[1:8] {
		if len(r.Permissions) != 0 {
			t.Errorf("vai trò %s quyền = %v, cần rỗng", r.Code, r.Permissions)
		}
	}
}

// TestRoleReadHolderCount bắt lỗi HolderCount không phản ánh số phân công hiện
// tại kể cả khóa/mở vô hiệu; chỉ đếm phân công theo vai trò được hỏi.
func TestRoleReadHolderCount(t *testing.T) {
	pool, u := setup(t)
	assignments := store.NewAssignmentRepo()
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

	w1 := seedRoleHolder(t, pool, "role-read-w1@minibox.vn", "Người kho một", now)
	w2 := seedRoleHolder(t, pool, "role-read-w2@minibox.vn", "Người kho hai", now)
	s1 := seedRoleHolder(t, pool, "role-read-s1@minibox.vn", "Người bán", now)

	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := assignments.Replace(ctx, w1, []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		}, now.Add(time.Minute)); err != nil {
			return err
		}
		if err := assignments.Replace(ctx, w2, []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hcm"}},
			{RoleCode: "sales"},
		}, now.Add(2*time.Minute)); err != nil {
			return err
		}
		return assignments.Replace(ctx, s1, []domain.Assignment{
			{RoleCode: "sales"},
		}, now.Add(3*time.Minute))
	})
	if err != nil {
		t.Fatal(err)
	}

	roles := listRoles(t, u)
	byCode := map[string]query.RoleView{}
	for _, r := range roles {
		byCode[r.Code] = r
	}
	if got := byCode["warehouse"].HolderCount; got != 2 {
		t.Errorf("warehouse HolderCount = %d, cần 2", got)
	}
	if got := byCode["sales"].HolderCount; got != 2 {
		t.Errorf("sales HolderCount = %d, cần 2 (w2 + s1)", got)
	}
	if got := byCode["owner"].HolderCount; got != 0 {
		t.Errorf("owner HolderCount = %d, cần 0", got)
	}
	if got := byCode["qc"].HolderCount; got != 0 {
		t.Errorf("qc HolderCount = %d, cần 0", got)
	}
}

// TestRoleReadGetWarehouse bắt lỗi Get không trả người giữ kèm đúng phạm vi
// farm/warehouse (kể cả không giới hạn) và HolderCount khớp số người giữ.
func TestRoleReadGetWarehouse(t *testing.T) {
	pool, u := setup(t)
	assignments := store.NewAssignmentRepo()
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	// Phạm vi chèn ngược bảng chữ cái để bắt lỗi tự sắp xếp phạm vi.
	wB := seedRoleHolder(t, pool, "role-read-get-b@minibox.vn", "Người B", now)
	wA := seedRoleHolder(t, pool, "role-read-get-a@minibox.vn", "Người A", now)
	wGlobal := seedRoleHolder(t, pool, "role-read-get-g@minibox.vn", "Người toàn hệ thống", now)

	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := assignments.Replace(ctx, wB, []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hcm", "kho-hn"}},
		}, now.Add(time.Minute)); err != nil {
			return err
		}
		if err := assignments.Replace(ctx, wA, []domain.Assignment{
			{RoleCode: "warehouse", Farms: []string{"farm-02", "farm-01"}},
		}, now.Add(2*time.Minute)); err != nil {
			return err
		}
		return assignments.Replace(ctx, wGlobal, []domain.Assignment{
			{RoleCode: "warehouse"},
		}, now.Add(3*time.Minute))
	})
	if err != nil {
		t.Fatal(err)
	}

	got := getRole(t, u, "warehouse")
	if got.Code != "warehouse" || got.Name != "Nhân viên kho" {
		t.Fatalf("Get = %+v, cần warehouse / Nhân viên kho", got)
	}
	if got.HolderCount != 3 {
		t.Fatalf("HolderCount = %d, cần 3", got.HolderCount)
	}
	if got.Holders == nil || len(got.Holders) != 3 {
		t.Fatalf("Holders = %v, cần 3 người giữ", got.Holders)
	}
	byID := map[uuid.UUID]query.HolderView{}
	for _, h := range got.Holders {
		byID[h.ID] = h
	}
	hB, ok := byID[wB]
	if !ok {
		t.Fatalf("thiếu người giữ %s trong %v", wB, got.Holders)
	}
	if hB.DisplayName != "Người B" {
		t.Errorf("DisplayName = %q, cần Người B", hB.DisplayName)
	}
	if !sameStrings(hB.Warehouses, []string{"kho-hcm", "kho-hn"}) {
		t.Errorf("Warehouses = %v, cần đúng tập [kho-hcm kho-hn]", hB.Warehouses)
	}
	if hB.Farms == nil || len(hB.Farms) != 0 {
		t.Errorf("Farms = %v, cần rỗng", hB.Farms)
	}
	hA := byID[wA]
	if !sameStrings(hA.Farms, []string{"farm-02", "farm-01"}) {
		t.Errorf("Farms = %v, cần đúng tập [farm-02 farm-01]", hA.Farms)
	}
	if hA.Warehouses == nil || len(hA.Warehouses) != 0 {
		t.Errorf("Warehouses = %v, cần rỗng", hA.Warehouses)
	}
	hG := byID[wGlobal]
	if hG.Farms == nil || len(hG.Farms) != 0 || hG.Warehouses == nil || len(hG.Warehouses) != 0 {
		t.Errorf("người toàn hệ thống Farms/Warehouses = %v/%v, cần rỗng/rỗng", hG.Farms, hG.Warehouses)
	}
	// Thứ tự người giữ ổn định theo tên hiển thị rồi id để màn hình không nhảy.
	wantOrder := []uuid.UUID{wA, wB, wGlobal}
	for i, want := range wantOrder {
		if got.Holders[i].ID != want {
			t.Fatalf("Holders[%d] = %s, cần %s (thứ tự theo tên hiển thị); đầy đủ %v", i, got.Holders[i].ID, want, got.Holders)
		}
	}
}

// TestRoleReadGetNotFound bắt lỗi Get mã lạ không trả NotFound.
func TestRoleReadGetNotFound(t *testing.T) {
	_, u := setup(t)
	useCase := query.NewRoles(u, store.NewRoleReader())
	var err error
	_ = u.Do(context.Background(), func(ctx context.Context) error {
		_, err = useCase.Get(ctx, "khong-co")
		return nil
	})
	wantKind(t, err, apperr.NotFound, "not_found")
}

// TestRoleReadGetEmptyPermissions bắt lỗi Get trả Permissions nil hoặc thiếu
// quyền đã seed: vai trò chưa có quyền cho danh sách rỗng, owner/technical đủ.
func TestRoleReadGetEmptyPermissions(t *testing.T) {
	_, u := setup(t)
	got := getRole(t, u, "sales")
	if got.Code != "sales" || got.HolderCount != 0 {
		t.Fatalf("Get sales = %+v", got)
	}
	if got.Permissions == nil || len(got.Permissions) != 0 {
		t.Errorf("sales Permissions = %v, cần rỗng không nil", got.Permissions)
	}
	if got.Holders == nil || len(got.Holders) != 0 {
		t.Errorf("sales Holders = %v, cần rỗng không nil", got.Holders)
	}
	owner := getRole(t, u, "owner")
	if !slices.Equal(owner.Permissions, domain.Permissions()) {
		t.Errorf("owner quyền = %v, cần đủ danh mục", owner.Permissions)
	}
	tech := getRole(t, u, "technical")
	if !slices.Equal(tech.Permissions, []string{domain.PermStaffRead, domain.PermAuditRead}) {
		t.Errorf("technical quyền = %v, cần đã sắp theo danh mục", tech.Permissions)
	}
}
