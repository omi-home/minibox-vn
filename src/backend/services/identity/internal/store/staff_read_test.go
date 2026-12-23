package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/store"
)

// counterTracer đếm số truy vấn pgx trong một transaction để chứng minh
// số câu SQL không tăng theo số nhân viên.
type counterTracer struct {
	n int
}

// TraceQueryStart đếm một lần truy vấn được bắt đầu.
func (c *counterTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n++
	return ctx
}

// TraceQueryEnd không làm gì; việc đếm ở TraceQueryStart.
func (c *counterTracer) TraceQueryEnd(_ context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {}

// insertStaff chèn tài khoản với loại, email, tên và trạng thái cho trước.
func insertStaff(t *testing.T, pool *pgxpool.Pool, kind, email, name, status string, version int, at time.Time) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO account (id, kind, email, email_normalized, display_name, status, version, created_at, updated_at)
		VALUES ($1, $2, $3, $3, $4, $5, $6, $7, $7)`, id, kind, email, name, status, version, at.UTC())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// insertTOTP chèn tín hiệu TOTP; confirmed nil là chưa xác nhận.
func insertTOTP(t *testing.T, pool *pgxpool.Pool, accountID uuid.UUID, confirmed *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	var conf any
	if confirmed != nil {
		conf = confirmed.UTC()
	}
	_, err := pool.Exec(context.Background(), `
		INSERT INTO totp_credential (id, account_id, secret_ciphertext, confirmed_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)`, uuid.NewV7(), accountID, []byte("secret-ma-hoa"), conf, now)
	if err != nil {
		t.Fatal(err)
	}
}

// insertSession chèn một phiên đăng nhập với methods cho trước.
func insertSession(t *testing.T, pool *pgxpool.Pool, accountID uuid.UUID, created time.Time, methods []string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO refresh_session (id, account_id, authenticated_at, last_refreshed_at, expires_at, created_at, updated_at, authentication_methods)
		VALUES ($1, $2, $3, $3, $4, $3, $3, $5)`,
		uuid.NewV7(), accountID, created.UTC(), created.Add(8*time.Hour).UTC(), methods)
	if err != nil {
		t.Fatal(err)
	}
}

// insertAssignment chèn một phân công, với farm và warehouse (có thể nil).
func insertAssignment(t *testing.T, pool *pgxpool.Pool, accountID uuid.UUID, roleCode string, farms, warehouses []string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	var roleID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM role WHERE code = $1`, roleCode).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	assignmentID := uuid.NewV7()
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignment (id, account_id, role_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4)`, assignmentID, accountID, roleID, now); err != nil {
		t.Fatal(err)
	}
	for _, code := range farms {
		if _, err := pool.Exec(ctx, `
			INSERT INTO role_assignment_scope (id, role_assignment_id, kind, code, created_at, updated_at)
			VALUES ($1, $2, 'farm', $3, $4, $4)`, uuid.NewV7(), assignmentID, code, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, code := range warehouses {
		if _, err := pool.Exec(ctx, `
			INSERT INTO role_assignment_scope (id, role_assignment_id, kind, code, created_at, updated_at)
			VALUES ($1, $2, 'warehouse', $3, $4, $4)`, uuid.NewV7(), assignmentID, code, now); err != nil {
			t.Fatal(err)
		}
	}
}

// listStaff gọi Staff.List trong một transaction.
func listStaff(t *testing.T, u *uow.UnitOfWork) []query.StaffView {
	t.Helper()
	uc := query.NewStaff(u, store.NewStaffReader())
	var got []query.StaffView
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		v, err := uc.List(ctx)
		got = v
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

// getStaff gọi Staff.Get trong một transaction.
func getStaff(t *testing.T, u *uow.UnitOfWork, id uuid.UUID) (query.StaffView, error) {
	t.Helper()
	uc := query.NewStaff(u, store.NewStaffReader())
	var got query.StaffView
	err := u.Do(context.Background(), func(ctx context.Context) error {
		v, err := uc.Get(ctx, id)
		got = v
		return err
	})
	return got, err
}

// normalizeWant đổi nil thành rỗng để slices.Equal so đúng mã và thứ tự.
func normalizeWant(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// findStaff tìm một nhân viên theo id trong danh sách.
func findStaff(t *testing.T, list []query.StaffView, id uuid.UUID) query.StaffView {
	t.Helper()
	for _, v := range list {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("id %v không có trong danh sách %+v", id, list)
	return query.StaffView{}
}

func TestStaffReadStaffOnlyOrderedByName(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	// Thứ tự tiếng Việt: An, Ánh, Bình, Cường, Đức, Vy. Không collation
	// vi-x-icu thì Ánh và Đức rơi xuống cuối theo byte.
	vy := insertStaff(t, pool, "staff", "vy@minibox.vn", "Vy", "active", 1, at)
	duc := insertStaff(t, pool, "staff", "duc@minibox.vn", "Đức", "active", 1, at)
	cu := insertStaff(t, pool, "staff", "cuong@minibox.vn", "Cường", "locked", 5, at)
	binh := insertStaff(t, pool, "staff", "binh@minibox.vn", "Bình", "active", 3, at)
	anh := insertStaff(t, pool, "staff", "anh@minibox.vn", "Ánh", "active", 1, at)
	an := insertStaff(t, pool, "staff", "an@minibox.vn", "An", "active", 2, at)
	insertStaff(t, pool, "customer", "khach@minibox.vn", "Khách", "active", 1, at)

	list := listStaff(t, u)
	if len(list) != 6 {
		t.Fatalf("List có %d phần tử, muốn 6 staff: %+v", len(list), list)
	}
	wantIDs := []uuid.UUID{an, anh, binh, cu, duc, vy}
	wantNames := []string{"An", "Ánh", "Bình", "Cường", "Đức", "Vy"}
	for i := range wantIDs {
		if list[i].ID != wantIDs[i] || list[i].DisplayName != wantNames[i] {
			t.Fatalf("List[%d] = %+v, muốn %s %s (thứ tự tiếng Việt)", i, list[i], wantIDs[i], wantNames[i])
		}
	}
	if list[0].Email != "an@minibox.vn" || list[0].Status != "active" || list[0].Version != 2 {
		t.Errorf("phần tử An = %+v", list[0])
	}
	if list[3].Status != "locked" || list[3].Version != 5 {
		t.Errorf("phần tử Cường = %+v", list[3])
	}
	if list[0].Assignments == nil || len(list[0].Assignments) != 0 {
		t.Fatalf("không phân công: Assignments = %v, muốn rỗng không nil", list[0].Assignments)
	}
}

func TestStaffReadLastSignInMFA(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	a := insertStaff(t, pool, "staff", "ma@minibox.vn", "Ma", "active", 1, at)
	b := insertStaff(t, pool, "staff", "nob@minibox.vn", "Nob", "active", 1, at)
	c := insertStaff(t, pool, "staff", "noc@minibox.vn", "Noc", "active", 1, at)

	t1 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t1.Add(2 * time.Hour)
	t4 := t1.Add(3 * time.Hour)
	// Nhân viên a: phiên pwd mới nhất t4 bỏ qua, phiên mfa mới nhất t3.
	insertSession(t, pool, a, t1, []string{"pwd"})
	insertSession(t, pool, a, t2, []string{"pwd", "mfa"})
	insertSession(t, pool, a, t3, []string{"pwd", "mfa"})
	insertSession(t, pool, a, t4, []string{"pwd"})
	// Nhân viên b: chỉ phiên pwd.
	insertSession(t, pool, b, t3, []string{"pwd"})
	// Nhân viên c: không phiên.

	list := listStaff(t, u)
	va := findStaff(t, list, a)
	if va.LastSignInAt == nil || !va.LastSignInAt.Equal(t3) {
		t.Fatalf("LastSignInAt a = %v, muốn %v", va.LastSignInAt, t3)
	}
	vb := findStaff(t, list, b)
	if vb.LastSignInAt != nil {
		t.Fatalf("LastSignInAt b = %v, muốn nil", vb.LastSignInAt)
	}
	if vc := findStaff(t, list, c); vc.LastSignInAt != nil {
		t.Fatalf("LastSignInAt c = %v, muốn nil", vc.LastSignInAt)
	}
	// Get cùng kết quả.
	got, err := getStaff(t, u, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSignInAt == nil || !got.LastSignInAt.Equal(t3) {
		t.Fatalf("Get LastSignInAt = %v, muốn %v", got.LastSignInAt, t3)
	}
}

func TestStaffReadMFAEnabled(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	confirmed := insertStaff(t, pool, "staff", "da-xac-nhan@minibox.vn", "DaXacNhan", "active", 1, at)
	unconfirmed := insertStaff(t, pool, "staff", "chua@minibox.vn", "Chua", "active", 1, at)
	none := insertStaff(t, pool, "staff", "khong@minibox.vn", "Khong", "active", 1, at)
	confAt := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	insertTOTP(t, pool, confirmed, &confAt)
	insertTOTP(t, pool, unconfirmed, nil)

	list := listStaff(t, u)
	if !findStaff(t, list, confirmed).MFAEnabled {
		t.Errorf("đã xác nhận: MFAEnabled = false, muốn true")
	}
	if findStaff(t, list, unconfirmed).MFAEnabled {
		t.Errorf("chưa xác nhận: MFAEnabled = true, muốn false")
	}
	if findStaff(t, list, none).MFAEnabled {
		t.Errorf("không có TOTP: MFAEnabled = true, muốn false")
	}
}

func TestStaffReadLastActiveOwner(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	owner1 := insertStaff(t, pool, "staff", "owner1@minibox.vn", "OwnerMot", "active", 1, at)
	other := insertStaff(t, pool, "staff", "other@minibox.vn", "Other", "active", 1, at)
	insertAssignment(t, pool, owner1, "owner", nil, nil)

	list := listStaff(t, u)
	if !findStaff(t, list, owner1).LastActiveOwner {
		t.Fatalf("một chủ shop: LastActiveOwner owner1 phải true: %+v", findStaff(t, list, owner1))
	}
	if findStaff(t, list, other).LastActiveOwner {
		t.Fatalf("không phải chủ shop: LastActiveOwner phải false")
	}
	got, err := getStaff(t, u, owner1)
	if err != nil || !got.LastActiveOwner {
		t.Fatalf("Get owner1 = %+v err %v, muốn LastActiveOwner true", got, err)
	}

	// Thêm chủ shop thứ hai đang active: cả hai đều không còn là cuối cùng.
	owner2 := insertStaff(t, pool, "staff", "owner2@minibox.vn", "OwnerHai", "active", 1, at)
	insertAssignment(t, pool, owner2, "owner", nil, nil)
	list = listStaff(t, u)
	if findStaff(t, list, owner1).LastActiveOwner {
		t.Fatalf("hai chủ shop: owner1 phải false")
	}
	if findStaff(t, list, owner2).LastActiveOwner {
		t.Fatalf("hai chủ shop: owner2 phải false")
	}
}

func TestStaffReadLastActiveOwnerScopedAndInactive(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	// Phân công owner có phạm vi bị giới hạn: không tính là chủ shop.
	scoped := insertStaff(t, pool, "staff", "scoped@minibox.vn", "Scoped", "active", 1, at)
	insertAssignment(t, pool, scoped, "owner", nil, []string{"kho-hn"})
	// Owner bị khóa không tính.
	locked := insertStaff(t, pool, "staff", "locked@minibox.vn", "Locked", "locked", 1, at)
	insertAssignment(t, pool, locked, "owner", nil, nil)
	// Owner pending không tính.
	pending := insertStaff(t, pool, "staff", "pending@minibox.vn", "Pending", "pending", 1, at)
	insertAssignment(t, pool, pending, "owner", nil, nil)
	// Chủ shop đang active, không giới hạn: chính là chủ shop cuối cùng.
	owner := insertStaff(t, pool, "staff", "owner@minibox.vn", "Owner", "active", 1, at)
	insertAssignment(t, pool, owner, "owner", nil, nil)

	list := listStaff(t, u)
	if !findStaff(t, list, owner).LastActiveOwner {
		t.Fatalf("chủ shop active duy nhất: LastActiveOwner phải true: %+v", findStaff(t, list, owner))
	}
	for _, tc := range []struct {
		label string
		id    uuid.UUID
	}{
		{"giới hạn phạm vi", scoped},
		{"bị khóa", locked},
		{"chưa kích hoạt", pending},
	} {
		if findStaff(t, list, tc.id).LastActiveOwner {
			t.Fatalf("%s: LastActiveOwner phải false: %+v", tc.label, findStaff(t, list, tc.id))
		}
		got, err := getStaff(t, u, tc.id)
		if err != nil {
			t.Fatalf("Get %s: %v", tc.label, err)
		}
		if got.LastActiveOwner {
			t.Fatalf("Get %s: LastActiveOwner phải false: %+v", tc.label, got)
		}
	}
	got, err := getStaff(t, u, owner)
	if err != nil {
		t.Fatalf("Get owner: %v", err)
	}
	if !got.LastActiveOwner {
		t.Fatalf("Get owner: LastActiveOwner phải true: %+v", got)
	}
}

func TestStaffReadGetCustomerNotFound(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	cust := insertStaff(t, pool, "customer", "khach2@minibox.vn", "Khach", "active", 1, at)
	staffID := insertStaff(t, pool, "staff", "staff2@minibox.vn", "Staff", "active", 1, at)

	_, err := getStaff(t, u, cust)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
		t.Fatalf("Get(customer) err = %v, muốn NotFound", err)
	}
	_, err = getStaff(t, u, uuid.NewV7())
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
		t.Fatalf("Get(id lạ) err = %v, muốn NotFound", err)
	}
	got, err := getStaff(t, u, staffID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != staffID {
		t.Fatalf("Get(staff) = %+v", got)
	}
}

func TestStaffReadAssignments(t *testing.T) {
	pool, u := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	a := insertStaff(t, pool, "staff", "phancong@minibox.vn", "PhanCong", "active", 1, at)
	insertAssignment(t, pool, a, "warehouse", nil, []string{"kho-hn", "kho-hcm"})
	insertAssignment(t, pool, a, "production", []string{"farm-01"}, nil)
	insertAssignment(t, pool, a, "sales", nil, nil)

	list := listStaff(t, u)
	v := findStaff(t, list, a)
	if len(v.Assignments) != 3 {
		t.Fatalf("Assignments = %+v, muốn 3", v.Assignments)
	}
	// Thứ tự theo position: sales (2), production (3), warehouse (4).
	want := []struct {
		code, name string
		farms      []string
		warehouses []string
	}{
		{"sales", "Bán hàng và CSKH", nil, nil},
		{"production", "Điều phối sản xuất", []string{"farm-01"}, nil},
		{"warehouse", "Nhân viên kho", nil, []string{"kho-hn", "kho-hcm"}},
	}
	for i, w := range want {
		got := v.Assignments[i]
		if got.RoleCode != w.code || got.RoleName != w.name {
			t.Errorf("Assignments[%d] = %q/%q, muốn %q/%q", i, got.RoleCode, got.RoleName, w.code, w.name)
		}
		if got.Farms == nil {
			t.Errorf("Assignments[%d].Farms nil, muốn rỗng không nil", i)
		} else if !slices.Equal(got.Farms, normalizeWant(w.farms)) {
			t.Errorf("Assignments[%d].Farms = %v, muốn %v", i, got.Farms, w.farms)
		}
		if got.Warehouses == nil {
			t.Errorf("Assignments[%d].Warehouses nil, muốn rỗng không nil", i)
		} else if !slices.Equal(got.Warehouses, normalizeWant(w.warehouses)) {
			t.Errorf("Assignments[%d].Warehouses = %v, muốn %v", i, got.Warehouses, w.warehouses)
		}
	}
}

func TestStaffReadSQLCountIndependentOfN(t *testing.T) {
	pool, _ := setup(t)
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	five := make([]uuid.UUID, 5)
	for i := range five {
		five[i] = insertStaff(t, pool, "staff", staffEmail(i), staffName(i), "active", 1, at)
		insertAssignment(t, pool, five[i], "warehouse", nil, []string{"kho-hn"})
	}
	count := func(label string) int {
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
		err = uow.New(traced).Do(context.Background(), func(ctx context.Context) error {
			out, err := query.NewStaff(uow.New(traced), store.NewStaffReader()).List(ctx)
			if err != nil {
				return err
			}
			_ = out
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		t.Logf("%s: %d truy vấn", label, counter.n)
		return counter.n
	}
	n5 := count("năm nhân viên")
	for i := 5; i < 15; i++ {
		id := insertStaff(t, pool, "staff", staffEmail(i), staffName(i), "active", 1, at)
		_ = id
		insertAssignment(t, pool, id, "warehouse", nil, []string{"kho-hn"})
	}
	n15 := count("mười lăm nhân viên")
	if n5 != n15 {
		t.Fatalf("số truy vấn tăng theo số nhân viên: 5 người %d, 15 người %d", n5, n15)
	}
	if n5 == 0 {
		t.Fatal("không ghi được truy vấn nào với tracer")
	}
}

func staffEmail(i int) string { return string(rune('a'+i)) + "-sqlcount@minibox.vn" }

func staffName(i int) string { return string(rune('A'+i)) + "SqlCount" }

// mustAppURL dựng lại AppURL của pool test: pool đã cấu hình với AppURL của
// setup, lấy lại từ pool config.
func mustAppURL(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	return pool.Config().ConnString()
}
