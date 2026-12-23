package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/api"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// failingRoleReader là RoleReader luôn trả lỗi để kiểm nhánh 500 của ListRoles.
type failingRoleReader struct{ err error }

// List trả lỗi đã cấu hình.
func (r failingRoleReader) List(_ context.Context) ([]query.RoleView, error) {
	return nil, r.err
}

// Get trả lỗi đã cấu hình.
func (r failingRoleReader) Get(_ context.Context, _ string) (query.RoleView, error) {
	return query.RoleView{}, r.err
}

// directTx chạy fn trực tiếp không transaction, cho reader giả ở test 500.
type directTx struct{}

// Do chạy fn như nó là.
func (directTx) Do(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

// roleItems đọc trường items của body GET /roles.
func roleItems(t *testing.T, r result) []map[string]any {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("GET /roles: %d %s", r.status, r.body)
	}
	raw, _ := r.json(t)["items"].([]any)
	items := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		item, _ := v.(map[string]any)
		items = append(items, item)
	}
	return items
}

// roleByCode tìm một vai trò trong danh sách theo code.
func roleByCode(t *testing.T, items []map[string]any, code string) map[string]any {
	t.Helper()
	for _, item := range items {
		if item["code"] == code {
			return item
		}
	}
	t.Fatalf("thiếu vai trò %s trong %+v", code, items)
	return nil
}

// roleHolders đọc trường holders của một vai trò.
func roleHolders(t *testing.T, item map[string]any) []map[string]any {
	t.Helper()
	raw, ok := item["holders"].([]any)
	if !ok {
		t.Fatalf("holders = %v, muốn mảng (kể cả khi rỗng)", item["holders"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		holder, _ := v.(map[string]any)
		out = append(out, holder)
	}
	return out
}

// wantRoleHeader kiểm code, tên, version và holderCount của một vai trò.
func wantRoleHeader(t *testing.T, item map[string]any, code, name string, version, holderCount float64) {
	t.Helper()
	if item["code"] != code || item["name"] != name {
		t.Fatalf("vai trò = %+v, muốn %s/%s", item, code, name)
	}
	if item["version"] != version {
		t.Errorf("%s.version = %v, muốn %v", code, item["version"], version)
	}
	if item["holderCount"] != holderCount {
		t.Errorf("%s.holderCount = %v, muốn %v", code, item["holderCount"], holderCount)
	}
}

// wantRolePerms kiểm tập quyền của một vai trò đúng nội dung và thứ tự.
func wantRolePerms(t *testing.T, item map[string]any, want []string) {
	t.Helper()
	got := wantStringSlice(t, item, "permissions")
	code, _ := item["code"].(string)
	if !slices.Equal(got, want) {
		t.Errorf("%s.permissions = %v, muốn %v", code, got, want)
	}
}

// putRolePermissions gọi PUT /roles/{code}/permissions.
func (e *env) putRolePermissions(t *testing.T, access, code string, version int, perms []string) result {
	t.Helper()
	return e.doJSON(t, http.MethodPut, "/roles/"+code+"/permissions", access, map[string]any{
		"version":     version,
		"permissions": perms,
	})
}

// getRole gọi GET /roles/{code} và kiểm 200.
func (e *env) getRole(t *testing.T, access, code string) map[string]any {
	t.Helper()
	r := e.do(t, http.MethodGet, "/roles/"+code, "", access, nil)
	if r.status != http.StatusOK {
		t.Fatalf("GET /roles/%s: %d %s", code, r.status, r.body)
	}
	return r.json(t)
}

// wantWarehouseUnchanged kiểm warehouse qua pool và repo thật không đổi sau
// PUT bị chặn: tập quyền rỗng, version 1 ngay cả khi actor thiếu quyền đọc.
func (e *env) wantWarehouseUnchanged(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	var version int
	var perms []string
	if err := e.pool.QueryRow(ctx,
		`SELECT r.version, COALESCE((SELECT array_agg(rp.permission_code ORDER BY rp.permission_code)
			FROM role_permission rp WHERE rp.role_id = r.id), ARRAY[]::text[]) FROM role r WHERE r.code = 'warehouse'`,
	).Scan(&version, &perms); err != nil {
		t.Fatalf("đọc warehouse qua pool: %v", err)
	}
	if version != 1 {
		t.Errorf("warehouse.version qua pool = %d, muốn 1 (không đổi)", version)
	}
	if len(perms) != 0 {
		t.Errorf("warehouse.permissions qua pool = %v, muốn rỗng (không đổi)", perms)
	}
	var role *domain.Role
	if err := uow.New(e.pool).Do(ctx, func(ctx context.Context) error {
		var err error
		role, err = store.NewRoleRepo().ForUpdate(ctx, "warehouse")
		return err
	}); err != nil {
		t.Fatalf("đọc warehouse qua repo: %v", err)
	}
	if role.Version() != 1 || len(role.Permissions()) != 0 {
		t.Errorf("warehouse qua repo = version %d perms %v, muốn 1/rỗng", role.Version(), role.Permissions())
	}
}

// wantHolder kiểm một người giữ vai trò kèm phạm vi đầy đủ.
func wantHolder(t *testing.T, holder map[string]any, id uuid.UUID, name string, farms, warehouses []string) {
	t.Helper()
	if holder["displayName"] != name || holder["id"] != id.String() {
		t.Fatalf("holder = %+v, muốn %s/%s", holder, name, id)
	}
	if got := wantStringSlice(t, map[string]any{"x": holder["farms"]}, "x"); !slices.Equal(got, farms) {
		t.Errorf("%s.farms = %v, muốn %v", name, got, farms)
	}
	if got := wantStringSlice(t, map[string]any{"x": holder["warehouses"]}, "x"); !slices.Equal(got, warehouses) {
		t.Errorf("%s.warehouses = %v, muốn %v", name, got, warehouses)
	}
}

// wantNoLogLeak kiểm log không chứa các secret đã biết trong test.
func (e *env) wantNoLogLeak(t *testing.T, access string) {
	t.Helper()
	logs := e.logs.String()
	for name, secretVal := range map[string]string{
		"mật khẩu": ownerPassword, "link kích hoạt": e.activationTok, "access token": access,
	} {
		if secretVal != "" && strings.Contains(logs, secretVal) {
			t.Errorf("log chứa %s", name)
		}
	}
}

// wantHolderAnh kiểm một người giữ là Ánh với hai kho kho-hn, kho-hcm và
// không giới hạn farm.
func wantHolderAnh(t *testing.T, holder map[string]any, scopedID uuid.UUID) {
	t.Helper()
	wantHolder(t, holder, scopedID, "Ánh", []string{}, []string{"kho-hn", "kho-hcm"})
}

// TestRoleListReturnsNineRoles kiểm đủ 9 vai trò theo thứ tự position với
// đúng tên, mô tả, giới hạn, tập quyền, version và số người giữ; holders
// ở danh sách luôn là mảng rỗng. Owner có đủ 6 quyền theo danh mục,
// technical có đúng hai quyền đã seed, sales chưa có quyền nào.
func TestRoleListReturnsNineRoles(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.do(t, http.MethodGet, "/roles", "", mfaAccess, nil)
	items := roleItems(t, r)
	if len(items) != 9 {
		t.Fatalf("items có %d vai trò, muốn 9: %+v", len(items), items)
	}
	wantOrder := []string{"owner", "sales", "production", "warehouse", "qc", "purchasing", "finance", "content", "technical"}
	for i, code := range wantOrder {
		if items[i]["code"] != code {
			t.Fatalf("items[%d].code = %v, muốn %s (thứ tự position)", i, items[i]["code"], code)
		}
	}

	owner := items[0]
	wantRoleHeader(t, owner, "owner", "Chủ shop", 1, 1)
	if owner["description"] != "Cấu hình, phân quyền, duyệt, báo cáo" ||
		owner["limitation"] != "Thao tác nhạy cảm phải xác thực lại." {
		t.Errorf("owner mô tả/giới hạn = %v/%v", owner["description"], owner["limitation"])
	}
	wantRolePerms(t, owner, []string{
		"identity.staff.read", "identity.staff.manage", "identity.assignment.manage",
		"identity.role.read", "identity.role.manage", "identity.audit.read",
	})
	if holders := roleHolders(t, owner); len(holders) != 0 {
		t.Errorf("owner.holders ở list = %+v, muốn rỗng", holders)
	}

	sales := roleByCode(t, items, "sales")
	wantRoleHeader(t, sales, "sales", "Bán hàng và CSKH", 1, 0)
	if sales["description"] != "Tạo và xác nhận đơn, giải quyết yêu cầu" ||
		sales["limitation"] != "Không tự xác nhận tiền vào nếu không được cấp quyền." {
		t.Errorf("sales mô tả/giới hạn = %v/%v", sales["description"], sales["limitation"])
	}
	wantRolePerms(t, sales, []string{})

	warehouse := roleByCode(t, items, "warehouse")
	wantRoleHeader(t, warehouse, "warehouse", "Nhân viên kho", 1, 1)
	wantRolePerms(t, warehouse, []string{})

	technical := roleByCode(t, items, "technical")
	wantRoleHeader(t, technical, "technical", "Kỹ thuật", 1, 1)
	wantRolePerms(t, technical, []string{"identity.staff.read", "identity.audit.read"})
	if holders := roleHolders(t, technical); len(holders) != 0 {
		t.Errorf("technical.holders ở list = %+v, muốn rỗng", holders)
	}
	wantNoSecretLeak(t, string(r.body))
	e.wantNoLogLeak(t, mfaAccess)
}

// TestRoleGetReturnsHolders kiểm GET /roles/{code} kèm người giữ và phạm vi:
// warehouse có Ánh hai kho và chủ shop toàn hệ thống theo thứ tự tên,
// technical có Ánh với một farm, owner có đúng chủ shop toàn hệ thống.
func TestRoleGetReturnsHolders(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	ownerID := e.ownerID(t)
	e.replaceOwnerAssignments(t,
		domain.Assignment{RoleCode: "owner"},
		domain.Assignment{RoleCode: "warehouse"},
	)
	mfaAccess, _ := e.loginMFA(t)

	item := e.getRole(t, mfaAccess, "warehouse")
	wantRoleHeader(t, item, "warehouse", "Nhân viên kho", 1, 2)
	if item["description"] != "Nhập, xuất, giữ hàng, điều chuyển, kiểm kê, đóng gói" ||
		item["limitation"] != "Trong phạm vi kho được giao." {
		t.Errorf("warehouse mô tả/giới hạn = %v/%v", item["description"], item["limitation"])
	}
	wantRolePerms(t, item, []string{})
	holders := roleHolders(t, item)
	if len(holders) != 2 {
		t.Fatalf("warehouse.holders = %+v, muốn 2 (Ánh, Chủ shop)", holders)
	}
	// Thứ tự theo display_name của DB (collation C: Chủ shop trước Ánh).
	wantHolder(t, holders[0], ownerID, "Chủ shop", []string{}, []string{})
	wantHolderAnh(t, holders[1], scopedID)

	item = e.getRole(t, mfaAccess, "technical")
	wantRoleHeader(t, item, "technical", "Kỹ thuật", 1, 1)
	holders = roleHolders(t, item)
	if len(holders) != 1 {
		t.Fatalf("technical.holders = %+v, muốn 1 (Ánh)", holders)
	}
	holder := holders[0]
	if holder["displayName"] != "Ánh" || holder["id"] != scopedID.String() {
		t.Fatalf("technical.holder = %+v, muốn Ánh/%s", holder, scopedID)
	}
	if got := wantStringSlice(t, map[string]any{"x": holder["farms"]}, "x"); !slices.Equal(got, []string{"farm-01"}) {
		t.Errorf("technical Ánh.farms = %v, muốn [farm-01]", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": holder["warehouses"]}, "x"); len(got) != 0 {
		t.Errorf("technical Ánh.warehouses = %v, muốn rỗng", got)
	}

	item = e.getRole(t, mfaAccess, "owner")
	holders = roleHolders(t, item)
	if len(holders) != 1 {
		t.Fatalf("owner.holders = %+v, muốn 1 (chủ shop)", holders)
	}
	if holders[0]["displayName"] != "Chủ shop" || holders[0]["id"] != ownerID.String() {
		t.Errorf("owner.holder = %+v, muốn Chủ shop/%s", holders[0], ownerID)
	}
	if got := wantStringSlice(t, map[string]any{"x": holders[0]["farms"]}, "x"); len(got) != 0 {
		t.Errorf("owner.holder.farms = %v, muốn rỗng (toàn hệ thống)", got)
	}
	if got := wantStringSlice(t, map[string]any{"x": holders[0]["warehouses"]}, "x"); len(got) != 0 {
		t.Errorf("owner.holder.warehouses = %v, muốn rỗng (toàn hệ thống)", got)
	}
}

// TestRoleGetNULCodeIs400 kiểm code chứa byte NUL (%00) bị bộ kiểm hợp đồng
// chặn 400 invalid_request trước handler nhờ pattern của tham số code.
func TestRoleGetNULCodeIs400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/roles/%00", "", mfaAccess, nil), http.StatusBadRequest, "invalid_request")
	wantProblem(t, e.putRolePermissions(t, mfaAccess, "%00", 1, []string{"identity.staff.read"}), http.StatusBadRequest, "invalid_request")
	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi code chứa NUL", got)
	}
}

// TestRoleListReaderErrorIs500 kiểm reader trả lỗi thường ở ListRoles thành
// 500 internal_error qua httpx.WriteProblem, không lộ chi tiết lỗi.
func TestRoleListReaderErrorIs500(t *testing.T) {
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

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := store.NewSigner(issuer, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil)
	if err != nil {
		t.Fatal(err)
	}
	tx := uow.New(pool)
	accounts, sessions, hasher, clock := store.NewAccountRepo(pool), store.NewSessionRepo(pool), store.NewArgon2Hasher(), realClock{}
	assignments := store.NewAssignmentRepo()
	limiter := store.NewAttemptRepo()
	mfa := store.NewMFARepo(mustTestCipher(t))
	login, err := command.NewLogin(ctx, tx, accounts, sessions, hasher, signer, clock, assignments, limiter, audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := command.NewCreateOwner(tx, accounts, assignments, clock).Handle(ctx, command.CreateOwnerInput{Email: ownerEmail, DisplayName: "Chủ shop"})
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := api.NewHandler(api.Deps{
		Verifier:          authn.NewVerifierWithKeys(issuer, "minibox", signer),
		Keys:              signer,
		Activate:          command.NewActivate(tx, accounts, hasher, clock),
		Login:             login,
		Refresh:           command.NewRefresh(tx, accounts, sessions, signer, clock, assignments),
		Logout:            command.NewLogout(tx, sessions, clock),
		Me:                query.NewMe(tx, accounts, mfa, assignments),
		EnrollMFA:         command.NewEnrollMFA(tx, accounts, mfa, clock),
		ConfirmMFA:        command.NewConfirmMFA(tx, accounts, sessions, mfa, assignments, limiter, audit.Writer{}, signer, clock),
		VerifyMFA:         command.NewVerifyMFA(tx, accounts, sessions, mfa, assignments, limiter, audit.Writer{}, signer, clock),
		ChangePassword:    command.NewChangePassword(tx, accounts, sessions, hasher, limiter, audit.Writer{}, clock),
		Staff:             query.NewStaff(tx, store.NewStaffReader()),
		CreateStaff:       command.NewCreateStaff(tx, accounts, store.NewRoleRepo(), assignments, audit.Writer{}, clock),
		ChangeAssignments: command.NewChangeAssignments(tx, accounts, store.NewRoleRepo(), assignments, audit.Writer{}, clock),
		LockStaff:         command.NewLockStaff(tx, accounts, sessions, assignments, audit.Writer{}, clock),
		ResetStaff:        command.NewResetStaff(tx, accounts, sessions, mfa, assignments, audit.Writer{}, clock),
		Roles:             query.NewRoles(directTx{}, failingRoleReader{err: errors.New("lỗi reader giả")}),
		ChangeRole:        command.NewChangeRole(tx, store.NewRoleRepo(), audit.Writer{}, clock),
		Ping:              pool.Ping,
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	e := &env{srv: srv, logs: logs, pool: pool, activationTok: out.ActivationToken}
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.do(t, http.MethodGet, "/roles", "", mfaAccess, nil)
	wantProblem(t, r, http.StatusInternalServerError, "internal_error")
	if strings.Contains(string(r.body), "lỗi reader giả") {
		t.Errorf("500 lộ chi tiết lỗi reader: %s", r.body)
	}
}

// TestRoleGetUnknownCodeIs404 kiểm mã vai trò lạ trả 404 not_found ở cả
// GET và PUT permissions, không có nhật ký role_changed.
func TestRoleGetUnknownCodeIs404(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/roles/khong-co", "", mfaAccess, nil), http.StatusNotFound, "not_found")
	wantProblem(t, e.putRolePermissions(t, mfaAccess, "khong-co", 1, []string{"identity.staff.read"}), http.StatusNotFound, "not_found")
	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi mã vai trò lạ", got)
	}
}

// TestRoleChangePermissionsSucceeds kiểm sửa tập quyền thành công: 204 body
// rỗng, tập quyền mới gộp trùng và sắp theo danh mục, version tăng 1,
// một dòng role_changed, log không chứa mật khẩu hay token.
func TestRoleChangePermissionsSucceeds(t *testing.T) {
	e := setup(t)
	e.activate(t)
	scopedID := e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	// Gửi ngược thứ tự danh mục và trùng một quyền: kết quả phải sắp theo
	// danh mục Permissions() và không trùng.
	r := e.putRolePermissions(t, mfaAccess, "warehouse", 1, []string{
		"identity.audit.read", "identity.staff.read", "identity.staff.read",
	})
	if r.status != http.StatusNoContent {
		t.Fatalf("changeRole: %d %s", r.status, r.body)
	}
	if len(r.body) != 0 {
		t.Errorf("changeRole body = %q, muốn rỗng", r.body)
	}

	item := e.getRole(t, mfaAccess, "warehouse")
	wantRolePerms(t, item, []string{"identity.staff.read", "identity.audit.read"})
	wantRoleHeader(t, item, "warehouse", "Nhân viên kho", 2, 1)
	holders := roleHolders(t, item)
	if len(holders) != 1 {
		t.Fatalf("warehouse.holders sau khi sửa = %+v, muốn 1 (Ánh)", holders)
	}
	wantHolderAnh(t, holders[0], scopedID)

	if got := e.auditCount(t, "role_changed"); got != 1 {
		t.Fatalf("role_changed = %d, muốn 1", got)
	}
	e.wantNoLogLeak(t, mfaAccess)
}

// TestRoleChangeOwnerIs409 kiểm sửa vai trò owner bị chặn 409
// role_immutable, không đổi tập quyền hay version, không nhật ký.
func TestRoleChangeOwnerIs409(t *testing.T) {
	e := setup(t)
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.putRolePermissions(t, mfaAccess, "owner", 1, []string{"identity.staff.read"})
	wantProblem(t, r, http.StatusConflict, "role_immutable")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi sửa owner", got)
	}
	item := e.getRole(t, mfaAccess, "owner")
	wantRolePerms(t, item, []string{
		"identity.staff.read", "identity.staff.manage", "identity.assignment.manage",
		"identity.role.read", "identity.role.manage", "identity.audit.read",
	})
	wantRoleHeader(t, item, "owner", "Chủ shop", 1, 1)
}

// TestRoleChangeUnknownPermissionIs400 kiểm mã quyền ngoài danh mục bị chặn
// 400 permission_unknown, tập quyền và version không đổi, không nhật ký.
func TestRoleChangeUnknownPermissionIs400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.putRolePermissions(t, mfaAccess, "warehouse", 1, []string{"identity.unknown.fake"})
	wantProblem(t, r, http.StatusBadRequest, "permission_unknown")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi mã quyền lạ", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleChangeStaleVersionIs409 kiểm version cũ bị chặn 409 conflict,
// tập quyền và version không đổi, không nhật ký.
func TestRoleChangeStaleVersionIs409(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.putRolePermissions(t, mfaAccess, "warehouse", 99, []string{"identity.staff.read"})
	wantProblem(t, r, http.StatusConflict, "conflict")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi version cũ", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleReadMissingPermissionIs403 kiểm thiếu quyền identity.role.read ở
// phạm vi toàn hệ thống bị chặn 403 forbidden ở cả list và get, dù đã qua
// MFA kiểm ở guard. Bỏ khai quyền đọc trong routes làm ca này hỏng.
func TestRoleReadMissingPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.grantCustomRole(t, "staff-reader", "Đọc nhân viên", 20, []string{domain.PermStaffRead})
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/roles", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	wantProblem(t, e.do(t, http.MethodGet, "/roles/warehouse", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
}

// TestRoleChangeMissingPermissionIs403 kiểm chỉ có identity.role.read mà
// thiếu identity.role.manage ở toàn hệ thống thì PUT bị chặn 403 forbidden,
// không đổi tập quyền, không nhật ký; GET vẫn đọc được.
// Bỏ khai quyền sửa trong routes làm ca này hỏng.
func TestRoleChangeMissingPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	e.grantCustomRole(t, "role-reader", "Đọc vai trò", 20, []string{domain.PermRoleRead})
	mfaAccess, _ := e.loginMFA(t)

	r := e.putRolePermissions(t, mfaAccess, "warehouse", 1, []string{"identity.staff.read"})
	wantProblem(t, r, http.StatusForbidden, "forbidden")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi thiếu role.manage", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleScopedPermissionIs403 kiểm quyền role.read và role.manage chỉ có
// ở wh:kho-hn vẫn bị chặn 403 forbidden cho cả đọc và sửa, vì route đòi
// quyền ở phạm vi toàn hệ thống.
func TestRoleScopedPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.insertCustomRole(t, "role-scoped", "Vai trò theo kho", 21, []string{domain.PermRoleRead, domain.PermRoleManage})
	e.replaceOwnerAssignments(t, domain.Assignment{RoleCode: "role-scoped", Warehouses: []string{"kho-hn"}})
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.do(t, http.MethodGet, "/roles", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	wantProblem(t, e.do(t, http.MethodGet, "/roles/warehouse", "", mfaAccess, nil), http.StatusForbidden, "forbidden")
	wantProblem(t, e.putRolePermissions(t, mfaAccess, "warehouse", 1, []string{"identity.staff.read"}), http.StatusForbidden, "forbidden")
	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi quyền chỉ ở kho-hn", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleChangePrivilegeExceededIs403 kiểm người có role.manage toàn hệ
// thống nhưng thiếu một quyền định cấp (identity.audit.read) bị chặn 403
// privilege_exceeded, tập quyền không đổi, không nhật ký.
func TestRoleChangePrivilegeExceededIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	e.grantCustomRole(t, "role-manager", "Quản lý vai trò", 20, []string{domain.PermRoleRead, domain.PermRoleManage})
	mfaAccess, _ := e.loginMFA(t)

	r := e.putRolePermissions(t, mfaAccess, "warehouse", 1, []string{"identity.audit.read"})
	wantProblem(t, r, http.StatusForbidden, "privilege_exceeded")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi vượt quyền của mình", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleChangeStaleAuthTimeIs401AndWritesNothing kiểm auth_time quá 5
// phút bị chặn 401 step_up_required ở changeRole, không đổi tập quyền,
// không nhật ký, trong khi cùng token đó vẫn đọc được GET /roles (route
// đọc không đòi step-up). Bỏ stepUp của ChangeRole trong routes làm ca
// PUT hỏng.
func TestRoleChangeStaleAuthTimeIs401AndWritesNothing(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	_, refresh := e.loginMFA(t)
	stale := e.staleAuthToken(t, refresh)

	if r := e.do(t, http.MethodGet, "/roles", "", stale, nil); r.status != http.StatusOK {
		t.Fatalf("GET /roles bằng token cũ auth_time: %d %s", r.status, r.body)
	}

	r := e.putRolePermissions(t, stale, "warehouse", 1, []string{"identity.staff.read"})
	wantProblem(t, r, http.StatusUnauthorized, "step_up_required")

	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi thiếu step-up", got)
	}
	e.wantWarehouseUnchanged(t)
}

// TestRoleWithoutMFAIs403 kiểm token chỉ pwd (chưa qua MFA) bị chặn 403
// mfa_required ở cả list, get và sửa trước khi xét quyền.
func TestRoleWithoutMFAIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	tok := e.login(t)
	access := tok["accessToken"].(string)

	wantProblem(t, e.do(t, http.MethodGet, "/roles", "", access, nil), http.StatusForbidden, "mfa_required")
	wantProblem(t, e.do(t, http.MethodGet, "/roles/warehouse", "", access, nil), http.StatusForbidden, "mfa_required")
	wantProblem(t, e.putRolePermissions(t, access, "warehouse", 1, []string{"identity.staff.read"}), http.StatusForbidden, "mfa_required")
	if got := e.auditCount(t, "role_changed"); got != 0 {
		t.Errorf("role_changed = %d, muốn 0 khi chưa qua MFA", got)
	}
	e.wantWarehouseUnchanged(t)
}
