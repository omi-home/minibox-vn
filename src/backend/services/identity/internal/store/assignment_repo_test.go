package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// newStaffAccount tạo tài khoản staff với email và trạng thái cho trước.
func newStaffAccount(t *testing.T, email string, status domain.AccountStatus, password bool) *domain.Account {
	t.Helper()
	a := newAccount(t, email)
	hash := ""
	if password {
		hash = "hash-mat-khau"
	}
	// newAccount đã tạo trạng thái pending; đổi thành trạng thái cần kiểm.
	a = domain.RestoreAccount(a.ID(), domain.KindStaff, a.Email(), a.EmailNormalized(), nil,
		a.DisplayName(), hash, status, a.Version(), a.CreatedAt(), a.UpdatedAt())
	return a
}

// wantGrants kiểm tra Grants bằng đúng want (so sánh RoleCode, RoleName,
// Permissions đã sắp theo danh mục, Farms, Warehouses).
func wantGrants(t *testing.T, got []domain.Grant, want []domain.Grant) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("số phân công = %d, cần %d: got %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.RoleCode != w.RoleCode {
			t.Errorf("phần tử %d: RoleCode = %q, cần %q", i, g.RoleCode, w.RoleCode)
		}
		if g.RoleName != w.RoleName {
			t.Errorf("phần tử %d: RoleName = %q, cần %q", i, g.RoleName, w.RoleName)
		}
		if !slices.Equal(g.Farms, w.Farms) {
			t.Errorf("phần tử %d: Farms = %v, cần %v", i, g.Farms, w.Farms)
		}
		if !slices.Equal(g.Warehouses, w.Warehouses) {
			t.Errorf("phần tử %d: Warehouses = %v, cần %v", i, g.Warehouses, w.Warehouses)
		}
		if !slices.Equal(g.Permissions, w.Permissions) {
			t.Errorf("phần tử %d: Permissions = %v, cần %v", i, g.Permissions, w.Permissions)
		}
	}
}

// TestAssignmentRepoRoundTrip bắt lỗi Replace→Grants trả sai vai trò, phạm
// vi hoặc quyền, hoặc lặp quyền/phạm vi: technical có 2 quyền và 2 mã kho,
// warehouse giới hạn kho và không quyền, production giới hạn farm, sales
// không giới hạn bên cạnh. Thứ tự Grants theo position tăng dần: sales (2)
// trước production (3) trước warehouse (4) trước technical (9). Fixtures
// dùng RestoreAccount để kiểm soát trạng thái.
func TestAssignmentRepoRoundTrip(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo := store.NewAssignmentRepo()
	ctx := context.Background()

	a := newStaffAccount(t, "assign-rt@x.vn", domain.StatusActive, true)
	now := a.CreatedAt()

	input := []domain.Assignment{
		{RoleCode: "technical", Warehouses: []string{"kho-hn", "kho-hcm"}},
		{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
		{RoleCode: "production", Farms: []string{"farm-01"}},
		{RoleCode: "sales"},
	}
	want := []domain.Grant{
		{
			Assignment:  domain.Assignment{RoleCode: "sales"},
			RoleName:    "Bán hàng và CSKH",
			Permissions: []string{},
		},
		{
			Assignment:  domain.Assignment{RoleCode: "production", Farms: []string{"farm-01"}},
			RoleName:    "Điều phối sản xuất",
			Permissions: []string{},
		},
		{
			Assignment:  domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
			RoleName:    "Nhân viên kho",
			Permissions: []string{},
		},
		{
			Assignment:  domain.Assignment{RoleCode: "technical", Warehouses: []string{"kho-hn", "kho-hcm"}},
			RoleName:    "Kỹ thuật",
			Permissions: []string{domain.PermStaffRead, domain.PermAuditRead},
		},
	}

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.Replace(ctx, a.ID(), input, now.Add(time.Minute))
	})
	if err != nil {
		t.Fatal(err)
	}

	var got []domain.Grant
	var empty []domain.Grant
	err = u.Do(ctx, func(ctx context.Context) error {
		var err error
		got, err = repo.Grants(ctx, a.ID())
		if err != nil {
			return err
		}
		// Tài khoản chưa có phân công nào thì Grants rỗng, không lỗi.
		empty, err = repo.Grants(ctx, uuid.NewV7())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	wantGrants(t, got, want)
	if len(empty) != 0 {
		t.Errorf("Grants của tài khoản lạ = %v, cần rỗng", empty)
	}
}

// TestAssignmentRepoReplaceEmpty bắt lỗi Replace với danh sách rỗng không
// xóa hết phân công cũ. Sau khi thay bằng rỗng, Grants phải rỗng và
// ActiveOwners không còn đếm tài khoản đó.
func TestAssignmentRepoReplaceEmpty(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo := store.NewAssignmentRepo()
	ctx := context.Background()

	a := newStaffAccount(t, "assign-empty@x.vn", domain.StatusActive, true)
	now := a.CreatedAt()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.Replace(ctx, a.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, now)
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotBefore []domain.Grant
	var nBefore int
	err = u.Do(ctx, func(ctx context.Context) error {
		var err error
		gotBefore, err = repo.Grants(ctx, a.ID())
		if err != nil {
			return err
		}
		nBefore, err = repo.ActiveOwners(ctx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBefore) != 1 || gotBefore[0].RoleCode != domain.OwnerRole {
		t.Fatalf("trước Replace rỗng, Grants = %+v, cần owner", gotBefore)
	}
	if nBefore != 1 {
		t.Fatalf("ActiveOwners trước Replace rỗng = %d, cần 1", nBefore)
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		return repo.Replace(ctx, a.ID(), nil, now.Add(time.Minute))
	})
	if err != nil {
		t.Fatal(err)
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.Grants(ctx, a.ID())
		if err != nil {
			return err
		}
		if len(got) != 0 {
			t.Errorf("sau Replace rỗng, Grants = %+v, cần rỗng", got)
		}
		n, err := repo.ActiveOwners(ctx)
		if err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("sau Replace rỗng, ActiveOwners = %d, cần 0", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAssignmentRepoUnknownRole bắt lỗi mã vai trò lạ không trả Validation
// assignment_invalid, hoặc không rollback (phân công cũ bị xóa dù Replace
// lỗi). Phân công cũ đã commit trước đó phải còn nguyên.
func TestAssignmentRepoUnknownRole(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo := store.NewAssignmentRepo()
	ctx := context.Background()

	a := newStaffAccount(t, "assign-unknown@x.vn", domain.StatusActive, true)
	now := a.CreatedAt()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.Replace(ctx, a.ID(), []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		}, now)
	})
	if err != nil {
		t.Fatal(err)
	}

	// Replace bằng một phân công mã lạ: phải trả assignment_invalid.
	err = u.Do(ctx, func(ctx context.Context) error {
		return repo.Replace(ctx, a.ID(), []domain.Assignment{{RoleCode: "vai-tro-la"}}, now.Add(time.Minute))
	})
	wantKind(t, err, apperr.Validation, "assignment_invalid")

	// Phân công cũ còn nguyên sau lỗi (rollback cả transaction gọi Replace).
	var gotAfter []domain.Grant
	err = u.Do(ctx, func(ctx context.Context) error {
		var err error
		gotAfter, err = repo.Grants(ctx, a.ID())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	wantGrants(t, gotAfter, []domain.Grant{{
		Assignment:  domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		RoleName:    "Nhân viên kho",
		Permissions: []string{},
	}})
}

// TestAssignmentRepoActiveOwners bắt lỗi ActiveOwners đếm cả chủ shop đang
// pending hoặc locked, hoặc đếm phân công owner bị giới hạn phạm vi
// (phải là toàn hệ thống), hoặc đếm tài khoản customer. Chỉ đếm owner
// không giới hạn của tài khoản staff đang active.
func TestAssignmentRepoActiveOwners(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo := store.NewAssignmentRepo()
	ctx := context.Background()

	activeOwner := newStaffAccount(t, "assign-owner-active@x.vn", domain.StatusActive, true)
	pendingOwner := newStaffAccount(t, "assign-owner-pending@x.vn", domain.StatusPending, false)
	lockedOwner := newStaffAccount(t, "assign-owner-locked@x.vn", domain.StatusLocked, true)
	activeWarehouse := newStaffAccount(t, "assign-warehouse@x.vn", domain.StatusActive, true)
	scopedOwner := newStaffAccount(t, "assign-owner-scoped@x.vn", domain.StatusActive, true)

	// Customer có owner trong DB không được đếm.
	customer := domain.NewAccount(uuid.NewV7(), domain.KindCustomer,
		"assign-customer@x.vn", "assign-customer@x.vn", "Khách", activeOwner.CreatedAt())
	customer = domain.RestoreAccount(customer.ID(), domain.KindCustomer, customer.Email(), customer.EmailNormalized(),
		nil, customer.DisplayName(), "hash-mat-khau", domain.StatusActive, customer.Version(),
		customer.CreatedAt(), customer.UpdatedAt())

	err := u.Do(ctx, func(ctx context.Context) error {
		for _, a := range []*domain.Account{activeOwner, pendingOwner, lockedOwner, activeWarehouse, scopedOwner, customer} {
			if err := accounts.Add(ctx, a); err != nil {
				return err
			}
		}
		if err := repo.Replace(ctx, activeOwner.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, activeOwner.CreatedAt()); err != nil {
			return err
		}
		if err := repo.Replace(ctx, pendingOwner.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, pendingOwner.CreatedAt()); err != nil {
			return err
		}
		if err := repo.Replace(ctx, lockedOwner.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, lockedOwner.CreatedAt()); err != nil {
			return err
		}
		if err := repo.Replace(ctx, activeWarehouse.ID(), []domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		}, activeWarehouse.CreatedAt()); err != nil {
			return err
		}
		// Owner bị giới hạn phạm vi bằng SQL trực tiếp (domain ValidateAssignments
		// cấm, nhưng DB cho phép): ActiveOwners phải bỏ qua vì không toàn hệ thống.
		if err := repo.Replace(ctx, scopedOwner.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, scopedOwner.CreatedAt()); err != nil {
			return err
		}
		now := scopedOwner.CreatedAt()
		if _, err := uow.Tx(ctx).Exec(ctx,
			`INSERT INTO role_assignment_scope (id, role_assignment_id, kind, code, created_at, updated_at)
			 SELECT $1, ra.id, 'warehouse', 'kho-hn', $2, $2 FROM role_assignment ra WHERE ra.account_id = $3`,
			uuid.NewV7(), now, scopedOwner.ID()); err != nil {
			return err
		}
		// Customer được giao owner: ActiveOwners chỉ đếm staff.
		return repo.Replace(ctx, customer.ID(), []domain.Assignment{{RoleCode: domain.OwnerRole}}, customer.CreatedAt())
	})
	if err != nil {
		t.Fatal(err)
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		n, err := repo.ActiveOwners(ctx)
		if err != nil {
			return err
		}
		if n != 1 {
			t.Errorf("ActiveOwners = %d, cần 1 (chỉ chủ shop staff đang active, toàn hệ thống)", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
