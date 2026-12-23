package domain_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
)

func warehouseCodes(n int) []string {
	codes := make([]string, n)
	for i := range codes {
		codes[i] = fmt.Sprintf("kho-%02d", i)
	}
	return codes
}

func farmCodes(n int) []string {
	codes := make([]string, n)
	for i := range codes {
		codes[i] = fmt.Sprintf("farm-%02d", i)
	}
	return codes
}

func mustAssignmentInvalid(t *testing.T, err error) {
	t.Helper()
	ae := mustAppErr(t, err)
	if ae.Code != "assignment_invalid" || ae.Kind != apperr.Validation {
		t.Fatalf("err = %v (%v), want assignment_invalid Validation", ae.Code, ae.Kind)
	}
}

func TestAssignmentErrorCodes(t *testing.T) {
	if domain.ErrAssignmentInvalid.Code != "assignment_invalid" ||
		domain.ErrAssignmentInvalid.Kind != apperr.Validation {
		t.Fatalf("ErrAssignmentInvalid = %v (%v)", domain.ErrAssignmentInvalid.Code, domain.ErrAssignmentInvalid.Kind)
	}
	if domain.ErrLastOwner.Code != "last_owner" || domain.ErrLastOwner.Kind != apperr.Conflict {
		t.Fatalf("ErrLastOwner = %v (%v)", domain.ErrLastOwner.Code, domain.ErrLastOwner.Kind)
	}
}

func TestValidateAssignmentsValid(t *testing.T) {
	valid := [][]domain.Assignment{
		nil,
		{{RoleCode: "warehouse"}},
		{{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}}},
		{{RoleCode: "production", Farms: []string{"farm-01"}}},
		{
			{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
			{RoleCode: "production", Farms: []string{"farm-01"}},
		},
		{{RoleCode: domain.OwnerRole}},
		// Mã phạm vi đúng biên của mẫu: một ký tự, 40 ký tự, gạch ngang cuối.
		{{RoleCode: "warehouse", Warehouses: []string{"a"}}},
		{{RoleCode: "warehouse", Warehouses: []string{strings.Repeat("a", 40)}}},
		{{RoleCode: "warehouse", Warehouses: []string{"kho-"}}},
		// Đúng 50 mã phạm vi.
		{{RoleCode: "warehouse", Warehouses: warehouseCodes(50)}},
	}
	for i, list := range valid {
		if err := domain.ValidateAssignments(list); err != nil {
			t.Fatalf("case %d (%+v): %v, want hợp lệ", i, list, err)
		}
	}
}

func TestValidateAssignmentsTotalScopeLimit(t *testing.T) {
	// Hai vai trò, mỗi vai trò 30 kho khác nhau → 60 phạm vi → bị từ chối.
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Warehouses: warehouseCodes(30)},
		{RoleCode: "production", Warehouses: farmCodes(30)},
	}))

	// Hai vai trò cùng 50 kho giống nhau → 50 phạm vi → hợp lệ.
	same := warehouseCodes(50)
	if err := domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Warehouses: same},
		{RoleCode: "production", Warehouses: same},
	}); err != nil {
		t.Fatalf("hai vai trò cùng 50 kho phải hợp lệ: %v", err)
	}

	// 25 farm ở vai trò này và 25 kho ở vai trò kia → 50 phạm vi → hợp lệ.
	if err := domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: farmCodes(25)},
		{RoleCode: "warehouse", Warehouses: warehouseCodes(25)},
	}); err != nil {
		t.Fatalf("25 farm + 25 kho phải hợp lệ: %v", err)
	}

	// Thêm một kho nữa (51 phạm vi) → bị từ chối.
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: farmCodes(25)},
		{RoleCode: "warehouse", Warehouses: warehouseCodes(26)},
	}))

	// Cùng một mã ở farm và ở kho tính là hai phạm vi: 25 mã chung mỗi kind
	// vẫn đủ 50, thêm đúng một mã kho mới → 51 → bị từ chối.
	shared := warehouseCodes(25)
	if err := domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: shared},
		{RoleCode: "warehouse", Warehouses: shared},
	}); err != nil {
		t.Fatalf("cùng mã ở farm và kho phải tính hai phạm vi, 50 hợp lệ: %v", err)
	}
	extra := append(slices.Clone(shared), "kho-extra")
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: shared},
		{RoleCode: "warehouse", Warehouses: extra},
	}))
}

func TestValidateAssignmentsDuplicateRole(t *testing.T) {
	err := domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		{RoleCode: "warehouse", Warehouses: []string{"kho-hcm"}},
	})
	mustAssignmentInvalid(t, err)
}

func TestValidateAssignmentsInvalidScopeCode(t *testing.T) {
	bad := []string{"", "Kho-HN", "-kho", "kho_hn", "kho hn", "kho.hn", "khô", strings.Repeat("a", 41)}
	for _, code := range bad {
		err := domain.ValidateAssignments([]domain.Assignment{
			{RoleCode: "warehouse", Warehouses: []string{code}},
		})
		if err == nil {
			t.Fatalf("mã kho %q phải bị từ chối", code)
		}
		mustAssignmentInvalid(t, err)
		err = domain.ValidateAssignments([]domain.Assignment{
			{RoleCode: "production", Farms: []string{code}},
		})
		if err == nil {
			t.Fatalf("mã farm %q phải bị từ chối", code)
		}
		mustAssignmentInvalid(t, err)
	}
}

func TestValidateAssignmentsTooManyCodes(t *testing.T) {
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Warehouses: warehouseCodes(51)},
	}))
	farms := make([]string, 51)
	for i := range farms {
		farms[i] = fmt.Sprintf("farm-%02d", i)
	}
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: farms},
	}))
	// Tổng số mã phạm vi của một phân công vượt 50 cũng bị từ chối.
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Farms: farms[:30], Warehouses: warehouseCodes(30)},
	}))
}

func TestValidateAssignmentsDuplicateScopeCode(t *testing.T) {
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm", "kho-hn"}},
	}))
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "production", Farms: []string{"farm-01", "farm-01"}},
	}))
	// Cùng một mã ở cả farm lẫn kho là hợp lệ vì kind khác nhau.
	if err := domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse", Farms: []string{"kho-hn"}, Warehouses: []string{"kho-hn"}},
	}); err != nil {
		t.Fatalf("cùng mã ở farm và kho phải hợp lệ: %v", err)
	}
}

func TestValidateAssignmentsOwnerScopedRejected(t *testing.T) {
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: domain.OwnerRole, Warehouses: []string{"kho-hn"}},
	}))
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: domain.OwnerRole, Farms: []string{"farm-01"}},
	}))
	mustAssignmentInvalid(t, domain.ValidateAssignments([]domain.Assignment{
		{RoleCode: "warehouse"},
		{RoleCode: domain.OwnerRole, Warehouses: []string{"kho-hn"}},
	}))
}

func TestEffectivePermissionsUnconstrained(t *testing.T) {
	got := domain.EffectivePermissions([]domain.Grant{
		{
			Assignment:  domain.Assignment{RoleCode: "warehouse"},
			RoleName:    "Nhân viên kho",
			Permissions: []string{domain.PermRoleRead, domain.PermStaffRead},
		},
	})
	want := map[string][]string{"*": {domain.PermStaffRead, domain.PermRoleRead}}
	if !slices.Equal(mapsKeys(got), []string{"*"}) {
		t.Fatalf("khóa = %v, want [*]", mapsKeys(got))
	}
	if !slices.Equal(got["*"], want["*"]) {
		t.Fatalf("quyền ở * = %v, want %v (đã sắp theo danh mục)", got["*"], want["*"])
	}
}

func mapsKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestEffectivePermissionsScopedKeys(t *testing.T) {
	got := domain.EffectivePermissions([]domain.Grant{
		{
			Assignment:  domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
			RoleName:    "Nhân viên kho",
			Permissions: []string{domain.PermStaffRead},
		},
		{
			Assignment:  domain.Assignment{RoleCode: "production", Farms: []string{"farm-01"}},
			RoleName:    "Sản xuất",
			Permissions: []string{domain.PermAuditRead},
		},
	})
	wantKeys := []string{"farm:farm-01", "wh:kho-hcm", "wh:kho-hn"}
	if !slices.Equal(mapsKeys(got), wantKeys) {
		t.Fatalf("khóa = %v, want %v", mapsKeys(got), wantKeys)
	}
	if !slices.Equal(got["wh:kho-hn"], []string{domain.PermStaffRead}) ||
		!slices.Equal(got["wh:kho-hcm"], []string{domain.PermStaffRead}) {
		t.Fatalf("quyền theo kho = %v", got)
	}
	if !slices.Equal(got["farm:farm-01"], []string{domain.PermAuditRead}) {
		t.Fatalf("quyền theo farm = %v", got)
	}
}

func TestEffectivePermissionsFarmsEmptyWarehousesSetHasNoGlobalKey(t *testing.T) {
	got := domain.EffectivePermissions([]domain.Grant{
		{
			Assignment:  domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
			RoleName:    "Nhân viên kho",
			Permissions: []string{domain.PermStaffRead},
		},
	})
	if _, ok := got["*"]; ok {
		t.Fatalf("Farms rỗng nhưng Warehouses có kho-hn thì không được có khóa *: %v", got)
	}
	if !slices.Equal(got["wh:kho-hn"], []string{domain.PermStaffRead}) {
		t.Fatalf("quyền theo kho = %v", got)
	}
}

func TestEffectivePermissionsMergesDeduplicatesSorts(t *testing.T) {
	grant := domain.Grant{
		Assignment: domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}},
		RoleName:   "Nhân viên kho",
		Permissions: []string{
			domain.PermAuditRead, domain.PermStaffRead, domain.PermAuditRead, domain.PermRoleRead,
		},
	}
	other := domain.Grant{
		Assignment:  domain.Assignment{RoleCode: "sales", Warehouses: []string{"kho-hn"}},
		RoleName:    "Bán hàng",
		Permissions: []string{domain.PermRoleManage, domain.PermStaffRead},
	}
	got := domain.EffectivePermissions([]domain.Grant{grant, other})
	want := []string{
		domain.PermStaffRead, domain.PermRoleRead, domain.PermRoleManage, domain.PermAuditRead,
	}
	if !slices.Equal(got["wh:kho-hn"], want) {
		t.Fatalf("quyền gộp = %v, want %v", got["wh:kho-hn"], want)
	}
	// Hàm không sửa tập quyền truyền vào.
	if !slices.Equal(grant.Permissions, []string{
		domain.PermAuditRead, domain.PermStaffRead, domain.PermAuditRead, domain.PermRoleRead,
	}) {
		t.Fatalf("EffectivePermissions sửa đầu vào: %v", grant.Permissions)
	}
}

func TestEffectivePermissionsEmpty(t *testing.T) {
	got := domain.EffectivePermissions(nil)
	if got == nil || len(got) != 0 {
		t.Fatalf("EffectivePermissions(nil) = %v, want map rỗng không nil", got)
	}
	got = domain.EffectivePermissions([]domain.Grant{
		{Assignment: domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}}, RoleName: "Nhân viên kho"},
	})
	// Vai trò không có quyền không tạo khóa nào.
	if len(got) != 0 {
		t.Fatalf("vai trò không quyền = %v, want map rỗng", got)
	}
}

func TestCoversGlobalOnly(t *testing.T) {
	actor := map[string][]string{
		"*":         {domain.PermStaffRead, domain.PermAuditRead},
		"wh:kho-hn": {domain.PermRoleManage},
	}
	if !domain.Covers(actor, []string{domain.PermStaffRead}) {
		t.Fatal("quyền ở * phải đạt")
	}
	if !domain.Covers(actor, []string{domain.PermStaffRead, domain.PermAuditRead}) {
		t.Fatal("mọi quyền ở * phải đạt")
	}
	if domain.Covers(actor, []string{domain.PermRoleManage}) {
		t.Fatal("quyền chỉ ở wh:kho-hn không được tính")
	}
	if domain.Covers(actor, []string{domain.PermStaffRead, domain.PermRoleManage}) {
		t.Fatal("thiếu một quyền ở * thì không đạt")
	}
	if !domain.Covers(actor, nil) {
		t.Fatal("không yêu cầu quyền nào thì đạt")
	}
	if !domain.Covers(nil, nil) {
		t.Fatal("actor rỗng, không yêu cầu quyền thì đạt")
	}
	if domain.Covers(nil, []string{domain.PermStaffRead}) {
		t.Fatal("actor rỗng không đạt quyền nào")
	}
	if domain.Covers(map[string][]string{"wh:kho-hn": {domain.PermStaffRead}}, []string{domain.PermStaffRead}) {
		t.Fatal("quyền theo phạm vi không bao giờ đạt Covers")
	}
}

func TestIsOwner(t *testing.T) {
	owner := domain.Grant{
		Assignment: domain.Assignment{RoleCode: domain.OwnerRole},
		RoleName:   "Chủ shop",
	}
	if !domain.IsOwner([]domain.Grant{owner}) {
		t.Fatal("owner không giới hạn phải là chủ shop")
	}
	if !domain.IsOwner([]domain.Grant{
		{Assignment: domain.Assignment{RoleCode: "warehouse"}},
		owner,
	}) {
		t.Fatal("có owner không giới hạn trong danh sách phải là chủ shop")
	}
	scopedWarehouse := owner
	scopedWarehouse.Warehouses = []string{"kho-hn"}
	if domain.IsOwner([]domain.Grant{scopedWarehouse}) {
		t.Fatal("owner bị giới hạn theo kho không phải chủ shop hiệu lực")
	}
	scopedFarm := owner
	scopedFarm.Farms = []string{"farm-01"}
	if domain.IsOwner([]domain.Grant{scopedFarm}) {
		t.Fatal("owner bị giới hạn theo farm không phải chủ shop hiệu lực")
	}
	if domain.IsOwner(nil) {
		t.Fatal("không có phân công thì không phải chủ shop")
	}
	if domain.IsOwner([]domain.Grant{{Assignment: domain.Assignment{RoleCode: "warehouse"}}}) {
		t.Fatal("vai trò thường không phải chủ shop")
	}
	if domain.IsOwner([]domain.Grant{{Assignment: domain.Assignment{RoleCode: "Owner"}}}) {
		t.Fatal("mã vai trò phân biệt hoa thường")
	}
}

func TestAssignmentLabel(t *testing.T) {
	owner := domain.Grant{
		Assignment: domain.Assignment{RoleCode: domain.OwnerRole},
		RoleName:   "Chủ shop",
	}
	if got := owner.Label(); got != "Chủ shop: Toàn hệ thống" {
		t.Fatalf("Label owner = %q, want Chủ shop: Toàn hệ thống", got)
	}
	wh := domain.Grant{
		Assignment: domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}},
		RoleName:   "Nhân viên kho",
	}
	if got := wh.Label(); got != "Nhân viên kho: kho-hn, kho-hcm" {
		t.Fatalf("Label kho = %q", got)
	}
	farm := domain.Grant{
		Assignment: domain.Assignment{RoleCode: "production", Farms: []string{"farm-01"}},
		RoleName:   "Sản xuất",
	}
	if got := farm.Label(); got != "Sản xuất: farm-01" {
		t.Fatalf("Label farm = %q", got)
	}
	// Phạm vi giữ nguyên thứ tự đã lưu: farm trước kho.
	both := domain.Grant{
		Assignment: domain.Assignment{
			RoleCode: "warehouse", Farms: []string{"farm-01"}, Warehouses: []string{"kho-hn"},
		},
		RoleName: "Nhân viên kho",
	}
	if got := both.Label(); got != "Nhân viên kho: farm-01, kho-hn" {
		t.Fatalf("Label cả farm và kho = %q", got)
	}
	unscoped := domain.Grant{
		Assignment: domain.Assignment{RoleCode: "warehouse"},
		RoleName:   "Nhân viên kho",
	}
	if got := unscoped.Label(); got != "Nhân viên kho: Toàn hệ thống" {
		t.Fatalf("Label không giới hạn = %q", got)
	}
}
