package database_test

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/internal/pgtest"
	"minibox/pkg/migrate"
	"minibox/services/identity/database"
)

func TestStateMatchesMigrations(t *testing.T) {
	pgtest.AssertState(t, "identity", os.DirFS("."))
}

// migratedConn áp toàn bộ migration lên một database test mới và trả kết
// nối bằng role app của identity; kết nối được đóng trong t.Cleanup.
func migratedConn(t *testing.T) *pgx.Conn {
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
	conn, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return conn
}

func TestCheckConstraints(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	const insert = `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $2, 'x', $3, now(), now())`
	cases := []struct {
		name, kind, status string
		ok                 bool
	}{
		{"hợp lệ", "staff", "pending", true},
		{"kind lạ", "admin", "active", false},
		{"status lạ", "customer", "banned", false},
	}
	for i, c := range cases {
		_, err := conn.Exec(ctx, insert, c.kind, string(rune('a'+i))+"@x.vn", c.status)
		var pgErr *pgconn.PgError
		switch {
		case c.ok && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case !c.ok && (!errors.As(err, &pgErr) || pgErr.Code != "23514"):
			t.Errorf("%s: cần SQLSTATE 23514, nhận %v", c.name, err)
		}
	}
}

func TestSessionMethodsUpgrade(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	// Chỉ áp 0001-0002 trước, để giống nâng cấp từ bản chưa có cột.
	entries, err := fs.ReadDir(scripts, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	early := fstest.MapFS{}
	for _, e := range entries {
		if e.Name() >= "0003" {
			continue
		}
		data, err := fs.ReadFile(scripts, path.Join("migrations", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		early[path.Join("migrations", e.Name())] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", early); err != nil {
		t.Fatalf("migrate 0001-0002: %v", err)
	}
	conn, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	// Lượt đầu phải đã áp 0002: bảng của MFA đã tồn tại trước khi thêm phiên cũ.
	var hasTOTPCredential bool
	err = conn.QueryRow(ctx,
		`SELECT to_regclass('identity.totp_credential') IS NOT NULL`).Scan(&hasTOTPCredential)
	if err != nil {
		t.Fatal(err)
	}
	if !hasTOTPCredential {
		t.Fatal("lượt migrate đầu chưa có bảng totp_credential")
	}

	var accountID, sessionID string
	err = conn.QueryRow(ctx, `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', 'session@x.vn', 'session@x.vn', 'x', 'active', now(), now())
		RETURNING id::text`).Scan(&accountID)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.QueryRow(ctx, `INSERT INTO identity.refresh_session
		(id, account_id, authenticated_at, last_refreshed_at, expires_at, revoked_at, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, now(), now(), now() + interval '8 hours', NULL, now(), now())
		RETURNING id::text`, accountID).Scan(&sessionID)
	if err != nil {
		t.Fatalf("thêm phiên cũ: %v", err)
	}

	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate 0003: %v", err)
	}

	var methods []string
	err = conn.QueryRow(ctx,
		`SELECT authentication_methods FROM identity.refresh_session WHERE id = $1`, sessionID).Scan(&methods)
	if err != nil {
		t.Fatalf("đọc phiên sau nâng cấp: %v", err)
	}
	if !slices.Equal(methods, []string{"pwd"}) {
		t.Errorf("authentication_methods = %v, muốn [pwd]", methods)
	}
	var gotAccount string
	var stillActive bool
	err = conn.QueryRow(ctx,
		`SELECT account_id::text, revoked_at IS NULL FROM identity.refresh_session WHERE id = $1`, sessionID).
		Scan(&gotAccount, &stillActive)
	if err != nil {
		t.Fatal(err)
	}
	if gotAccount != accountID || !stillActive {
		t.Errorf("phiên cũ đổi sau nâng cấp: account_id=%s còn hiệu lực=%v", gotAccount, stillActive)
	}
}

func TestOneTOTPCredentialPerAccount(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	var accountID string
	err := conn.QueryRow(ctx, `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', 'a@x.vn', 'a@x.vn', 'x', 'active', now(), now())
		RETURNING id::text`).Scan(&accountID)
	if err != nil {
		t.Fatal(err)
	}

	const insert = `INSERT INTO identity.totp_credential
		(id, account_id, secret_ciphertext, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, '\x00', now(), now())`
	if _, err := conn.Exec(ctx, insert, accountID); err != nil {
		t.Fatalf("thông tin TOTP đầu tiên: %v", err)
	}
	_, err = conn.Exec(ctx, insert, accountID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("thông tin TOTP thứ hai: cần SQLSTATE 23505, nhận %v", err)
	}
}

func TestAttemptLimitConstraints(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	const insert = `INSERT INTO identity.attempt_limit
		(id, subject, failure_count, last_failed_at, locked_until, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, now(), NULL, now(), now())`
	if _, err := conn.Exec(ctx, insert, "subj-a", 1); err != nil {
		t.Fatalf("đối tượng đếm lần thử đầu tiên: %v", err)
	}

	var pgErr *pgconn.PgError
	_, err := conn.Exec(ctx, insert, "subj-b", -1)
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Errorf("failure_count âm: cần SQLSTATE 23514, nhận %v", err)
	}

	_, err = conn.Exec(ctx, insert, "subj-a", 1)
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("subject trùng: cần SQLSTATE 23505, nhận %v", err)
	}
}

func TestAuditLogAppendOnly(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	var accountID string
	err := conn.QueryRow(ctx, `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', 'audit@x.vn', 'audit@x.vn', 'x', 'active', now(), now())
		RETURNING id::text`).Scan(&accountID)
	if err != nil {
		t.Fatal(err)
	}

	var auditID string
	err = conn.QueryRow(ctx, `INSERT INTO identity.audit_log
		(id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
		 trace_id, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, 'Kẻ thực hiện', 'staff_locked', 'account', $2, 'Đối tượng', 'trace-1', now(), now())
		RETURNING id::text`, accountID, accountID).Scan(&auditID)
	if err != nil {
		t.Fatalf("ghi nhật ký: %v", err)
	}

	var actorID, actorName, action, targetKind, targetName, traceID string
	var targetID string
	var before, after []string
	err = conn.QueryRow(ctx, `SELECT actor_account_id::text, actor_name, action, target_kind,
		target_id::text, target_name, before_values, after_values, trace_id
		FROM identity.audit_log WHERE id = $1`, auditID).
		Scan(&actorID, &actorName, &action, &targetKind, &targetID, &targetName, &before, &after, &traceID)
	if err != nil {
		t.Fatalf("đọc nhật ký: %v", err)
	}
	if actorID != accountID || actorName != "Kẻ thực hiện" || action != "staff_locked" ||
		targetKind != "account" || targetID != accountID || targetName != "Đối tượng" || traceID != "trace-1" {
		t.Errorf("dòng nhật ký lệch: actor=%s/%s action=%s target=%s/%s/%s trace=%s",
			actorID, actorName, action, targetKind, targetID, targetName, traceID)
	}
	if len(before) != 0 || len(after) != 0 {
		t.Errorf("before/after = %v/%v, muốn rỗng theo mặc định '{}'", before, after)
	}

	var pgErr *pgconn.PgError
	_, err = conn.Exec(ctx, `UPDATE identity.audit_log SET action = 'forged' WHERE id = $1`, auditID)
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("sửa nhật ký: cần SQLSTATE 42501, nhận %v", err)
	}

	_, err = conn.Exec(ctx, `DELETE FROM identity.audit_log WHERE id = $1`, auditID)
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("xóa nhật ký: cần SQLSTATE 42501, nhận %v", err)
	}

	var still string
	err = conn.QueryRow(ctx, `SELECT action FROM identity.audit_log WHERE id = $1`, auditID).Scan(&still)
	if err != nil {
		t.Fatalf("dòng nhật ký biến mất sau UPDATE/DELETE bị chặn: %v", err)
	}
	if still != "staff_locked" {
		t.Errorf("action sau khi bị chặn UPDATE = %s, muốn staff_locked", still)
	}
}

func TestRoleAssignmentConstraints(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	var accountID, roleID, assignmentID string
	err := conn.QueryRow(ctx, `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', 'role@x.vn', 'role@x.vn', 'x', 'active', now(), now())
		RETURNING id::text`).Scan(&accountID)
	if err != nil {
		t.Fatal(err)
	}

	err = conn.QueryRow(ctx, `INSERT INTO identity.role
		(id, code, name, description, limitation, position, version, created_at, updated_at)
		VALUES (gen_random_uuid(), 'warehouse-staff', 'Nhân viên kho', 'mô tả', 'giới hạn', 90, 1, now(), now())
		RETURNING id::text`).Scan(&roleID)
	if err != nil {
		t.Fatalf("tạo vai trò: %v", err)
	}

	err = conn.QueryRow(ctx, `INSERT INTO identity.role_assignment
		(id, account_id, role_id, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, now(), now())
		RETURNING id::text`, accountID, roleID).Scan(&assignmentID)
	if err != nil {
		t.Fatalf("giao vai trò đầu tiên: %v", err)
	}

	var pgErr *pgconn.PgError
	_, err = conn.Exec(ctx, `INSERT INTO identity.role_assignment
		(id, account_id, role_id, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, now(), now())`, accountID, roleID)
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("giao trùng vai trò: cần SQLSTATE 23505, nhận %v", err)
	}

	const insertScope = `INSERT INTO identity.role_assignment_scope
		(id, role_assignment_id, kind, code, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $3, now(), now())`
	if _, err := conn.Exec(ctx, insertScope, assignmentID, "farm", "farm-01"); err != nil {
		t.Fatalf("phạm vi hợp lệ: %v", err)
	}

	_, err = conn.Exec(ctx, insertScope, assignmentID, "store", "kho-01")
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Errorf("kind lạ: cần SQLSTATE 23514, nhận %v", err)
	}

	if _, err := conn.Exec(ctx, `DELETE FROM identity.role_assignment WHERE id = $1`, assignmentID); err != nil {
		t.Fatalf("xóa phân công: %v", err)
	}
	var scopes int64
	err = conn.QueryRow(ctx,
		`SELECT count(*) FROM identity.role_assignment_scope WHERE role_assignment_id = $1`, assignmentID).
		Scan(&scopes)
	if err != nil {
		t.Fatalf("đếm phạm vi sau khi xóa phân công: %v", err)
	}
	if scopes != 0 {
		t.Errorf("phạm vi còn %d dòng sau khi xóa phân công, muốn 0", scopes)
	}
}

func TestSeedStaffRoles(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	// Chỉ áp tới 0006 trước để chèn tài khoản giống nâng cấp từ bản chưa có dữ liệu mẫu.
	entries, err := fs.ReadDir(scripts, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	early := fstest.MapFS{}
	for _, e := range entries {
		if e.Name() >= "0007" {
			continue
		}
		data, err := fs.ReadFile(scripts, path.Join("migrations", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		early[path.Join("migrations", e.Name())] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", early); err != nil {
		t.Fatalf("migrate tới 0006: %v", err)
	}
	conn, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	const insertAccount = `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $2, 'x', $3, now(), now())
		RETURNING id::text`
	var staffID, pendingStaffID, customerID string
	if err := conn.QueryRow(ctx, insertAccount, "staff", "seed-staff@x.vn", "active").Scan(&staffID); err != nil {
		t.Fatal(err)
	}
	// Nhân viên thứ hai còn pending: seed phải giao owner cho cả hai, không chỉ active.
	if err := conn.QueryRow(ctx, insertAccount, "staff", "seed-staff-pending@x.vn", "pending").Scan(&pendingStaffID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, insertAccount, "customer", "seed-customer@x.vn", "active").Scan(&customerID); err != nil {
		t.Fatal(err)
	}

	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate 0007: %v", err)
	}

	type wantRole struct {
		code, name, description, limitation string
		position                            int32
	}
	wantRoles := []wantRole{
		{"owner", "Chủ shop", "Cấu hình, phân quyền, duyệt, báo cáo", "Thao tác nhạy cảm phải xác thực lại.", 1},
		{"sales", "Bán hàng và CSKH", "Tạo và xác nhận đơn, giải quyết yêu cầu", "Không tự xác nhận tiền vào nếu không được cấp quyền.", 2},
		{"production", "Điều phối sản xuất", "Duyệt năng lực, farm, máy, mẻ in, tiến độ", "Trong phạm vi farm được giao.", 3},
		{"warehouse", "Nhân viên kho", "Nhập, xuất, giữ hàng, điều chuyển, kiểm kê, đóng gói", "Trong phạm vi kho được giao.", 4},
		{"qc", "QC và bảo hành", "Checklist, phân loại lỗi, xử lý bảo hành", "Không tự chuyển hàng lỗi thành hàng bán được.", 5},
		{"purchasing", "Mua hàng", "Nhà cung cấp, đơn mua, nhận hàng, trả hàng", "Duyệt theo hạn mức.", 6},
		{"finance", "Tài chính", "Thu chi, cọc, hoàn tiền, công nợ, COD, hóa đơn", "Không sửa, xóa giao dịch đã ghi nhận.", 7},
		{"content", "Nội dung", "Sản phẩm, blog, media, bình luận", "Xuất bản theo quyền và quy trình duyệt.", 8},
		{"technical", "Kỹ thuật", "Tích hợp, đồng bộ, lỗi, tác vụ nền", "Mặc định không thu chi, không đọc toàn bộ dữ liệu cá nhân.", 9},
	}
	rows, err := conn.Query(ctx, `SELECT code, name, description, limitation, position
		FROM identity.role ORDER BY position`)
	if err != nil {
		t.Fatalf("đọc vai trò mẫu: %v", err)
	}
	defer rows.Close()
	var gotRoles []wantRole
	for rows.Next() {
		var r wantRole
		if err := rows.Scan(&r.code, &r.name, &r.description, &r.limitation, &r.position); err != nil {
			t.Fatal(err)
		}
		gotRoles = append(gotRoles, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(gotRoles) != len(wantRoles) {
		t.Fatalf("số vai trò = %d, muốn %d: %+v", len(gotRoles), len(wantRoles), gotRoles)
	}
	for i, want := range wantRoles {
		if gotRoles[i] != want {
			t.Errorf("vai trò giữ vị trí %d: nhận %+v, muốn %+v", i+1, gotRoles[i], want)
		}
	}

	permRows, err := conn.Query(ctx, `SELECT r.code, p.permission_code
		FROM identity.role r LEFT JOIN identity.role_permission p ON p.role_id = r.id
		ORDER BY r.position, p.permission_code`)
	if err != nil {
		t.Fatalf("đọc quyền mẫu: %v", err)
	}
	defer permRows.Close()
	gotPerms := map[string][]string{}
	for permRows.Next() {
		var code, perm *string
		if err := permRows.Scan(&code, &perm); err != nil {
			t.Fatal(err)
		}
		if perm != nil {
			gotPerms[*code] = append(gotPerms[*code], *perm)
		}
	}
	if err := permRows.Err(); err != nil {
		t.Fatal(err)
	}
	wantPerms := map[string][]string{
		"owner": {
			"identity.assignment.manage", "identity.audit.read", "identity.role.manage",
			"identity.role.read", "identity.staff.manage", "identity.staff.read",
		},
		"technical": {"identity.audit.read", "identity.staff.read"},
	}
	for _, want := range wantRoles {
		wantList := wantPerms[want.code]
		if !slices.Equal(gotPerms[want.code], wantList) {
			t.Errorf("quyền của %s: nhận %v, muốn %v", want.code, gotPerms[want.code], wantList)
		}
	}

	var staffRoles []string
	staffRows, err := conn.Query(ctx, `SELECT r.code FROM identity.role_assignment ra
		JOIN identity.role r ON r.id = ra.role_id WHERE ra.account_id = $1 ORDER BY r.position`, staffID)
	if err != nil {
		t.Fatalf("đọc phân công của staff: %v", err)
	}
	defer staffRows.Close()
	for staffRows.Next() {
		var code string
		if err := staffRows.Scan(&code); err != nil {
			t.Fatal(err)
		}
		staffRoles = append(staffRoles, code)
	}
	if err := staffRows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(staffRoles, []string{"owner"}) {
		t.Errorf("vai trò của staff: nhận %v, muốn [owner]", staffRoles)
	}

	// Staff thứ hai còn pending cũng phải được giao owner (bắt lỗi seed chỉ
	// giao cho một staff, chỉ giao cho active, hoặc mất `+ rn` gây trùng khóa).
	var pendingRoles []string
	pendingRows, err := conn.Query(ctx, `SELECT r.code FROM identity.role_assignment ra
		JOIN identity.role r ON r.id = ra.role_id WHERE ra.account_id = $1 ORDER BY r.position`, pendingStaffID)
	if err != nil {
		t.Fatalf("đọc phân công của staff pending: %v", err)
	}
	defer pendingRows.Close()
	for pendingRows.Next() {
		var code string
		if err := pendingRows.Scan(&code); err != nil {
			t.Fatal(err)
		}
		pendingRoles = append(pendingRoles, code)
	}
	if err := pendingRows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pendingRoles, []string{"owner"}) {
		t.Errorf("vai trò của staff pending: nhận %v, muốn [owner]", pendingRoles)
	}

	var staffScopes, customerAssignments int64
	err = conn.QueryRow(ctx, `SELECT count(*) FROM identity.role_assignment_scope s
		JOIN identity.role_assignment ra ON ra.id = s.role_assignment_id
		WHERE ra.account_id = $1`, staffID).Scan(&staffScopes)
	if err != nil {
		t.Fatal(err)
	}
	if staffScopes != 0 {
		t.Errorf("phạm vi của owner: %d dòng, muốn 0 (toàn hệ thống)", staffScopes)
	}
	err = conn.QueryRow(ctx,
		`SELECT count(*) FROM identity.role_assignment WHERE account_id = $1`, customerID).
		Scan(&customerAssignments)
	if err != nil {
		t.Fatal(err)
	}
	if customerAssignments != 0 {
		t.Errorf("phân công của customer: %d, muốn 0", customerAssignments)
	}
}

func TestIdempotencyKeyConstraints(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	const insertAccount = `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', $1, $1, $2, 'active', now(), now())
		RETURNING id::text`
	var anhID, ducID string
	if err := conn.QueryRow(ctx, insertAccount, "anh@x.vn", "Ánh").Scan(&anhID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, insertAccount, "duc@x.vn", "Đức").Scan(&ducID); err != nil {
		t.Fatal(err)
	}

	const insert = `INSERT INTO identity.idempotency_key
		(id, account_id, request_key, request_hash, response_body, created_at, updated_at)
		VALUES ($1, $2, $3, $4, NULL, $5, $6)`
	const (
		firstID    = "00000000-0000-0000-0000-000000000001"
		secondID   = "00000000-0000-0000-0000-000000000002"
		rejectedID = "00000000-0000-0000-0000-000000000003"
		requestKey = "00000000-0000-0000-0000-0000000000aa"
		newKey     = "00000000-0000-0000-0000-0000000000bb"
		unknownID  = "00000000-0000-0000-0000-0000000000ff"
	)
	hash, now := []byte{1}, time.Now()
	// response_body để NULL: thao tác có link không lưu nội dung trả về.
	if _, err := conn.Exec(ctx, insert, firstID, anhID, requestKey, hash, now, now); err != nil {
		t.Fatalf("khóa đầu tiên: %v", err)
	}
	if _, err := conn.Exec(ctx, insert, secondID, ducID, requestKey, hash, now, now); err != nil {
		t.Fatalf("cùng request_key ở tài khoản khác: %v", err)
	}

	rejected := []struct {
		name, code, detail string // detail: tên ràng buộc, hoặc tên cột với 23502
		args               []any
	}{
		{"trùng tài khoản và khóa", "23505", "uq_idempotency_key_account_id_request_key",
			[]any{rejectedID, anhID, requestKey, []byte{2}, now, now}},
		{"trùng id", "23505", "pk_idempotency_key", []any{firstID, anhID, newKey, hash, now, now}},
		{"tài khoản lạ", "23503", "fk_idempotency_key_account",
			[]any{rejectedID, unknownID, newKey, hash, now, now}},
		{"thiếu account_id", "23502", "account_id", []any{rejectedID, nil, newKey, hash, now, now}},
		{"thiếu request_key", "23502", "request_key", []any{rejectedID, anhID, nil, hash, now, now}},
		{"thiếu request_hash", "23502", "request_hash", []any{rejectedID, anhID, newKey, nil, now, now}},
		{"thiếu created_at", "23502", "created_at", []any{rejectedID, anhID, newKey, hash, nil, now}},
		{"thiếu updated_at", "23502", "updated_at", []any{rejectedID, anhID, newKey, hash, now, nil}},
	}
	for _, c := range rejected {
		_, err := conn.Exec(ctx, insert, c.args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) {
			t.Errorf("%s: cần SQLSTATE %s, nhận %v", c.name, c.code, err)
		} else if got := cmp.Or(pgErr.ConstraintName, pgErr.ColumnName); pgErr.Code != c.code || got != c.detail {
			t.Errorf("%s: nhận %s %s, muốn %s %s", c.name, pgErr.Code, got, c.code, c.detail)
		}
	}

	var hasIndex bool
	if err := conn.QueryRow(ctx,
		`SELECT to_regclass('identity.ix_idempotency_key_created_at') IS NOT NULL`).Scan(&hasIndex); err != nil {
		t.Fatal(err)
	}
	if !hasIndex {
		t.Error("thiếu index ix_idempotency_key_created_at")
	}

	rows, err := conn.Query(ctx, `SELECT id::text FROM identity.idempotency_key ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{firstID, secondID}) {
		t.Errorf("sau các lần bị từ chối còn %v, muốn hai dòng đầu", ids)
	}

	tag, err := conn.Exec(ctx, `DELETE FROM identity.idempotency_key WHERE id = $1`, firstID)
	if err != nil {
		t.Fatalf("role app xóa khóa: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Errorf("xóa %d dòng, muốn 1", tag.RowsAffected())
	}
}

func TestOutboxConstraints(t *testing.T) {
	ctx := context.Background()
	conn := migratedConn(t)

	const insert = `INSERT INTO identity.outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	const (
		firstID    = "00000000-0000-0000-0000-000000000011"
		secondID   = "00000000-0000-0000-0000-000000000012"
		rejectedID = "00000000-0000-0000-0000-000000000013"
	)
	now := time.Now()
	body := []byte(`{"accountId":"00000000-0000-0000-0000-0000000000aa","kind":"staff"}`)
	traceparent := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	if _, err := conn.Exec(ctx, insert, firstID, "identity.AccountRegistered.v1", body, traceparent, 0, now, nil, now, now); err != nil {
		t.Fatalf("dòng outbox đầu tiên: %v", err)
	}
	// attempt_count để mặc định 0 khi không ghi cột này.
	var defaultAttempt int32
	if err := conn.QueryRow(ctx, `INSERT INTO identity.outbox
		(id, event_name, body, traceparent, next_attempt_at, sent_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING attempt_count`, secondID, "identity.AccountRegistered.v1", body, traceparent, now, nil, now, now).
		Scan(&defaultAttempt); err != nil {
		t.Fatalf("dòng outbox không ghi attempt_count: %v", err)
	}
	if defaultAttempt != 0 {
		t.Errorf("attempt_count mặc định = %d, muốn 0", defaultAttempt)
	}

	rejected := []struct {
		name, code, detail string
		args               []any
	}{
		{"attempt_count âm", "23514", "ck_outbox_attempt_count",
			[]any{rejectedID, "identity.AccountRegistered.v1", body, traceparent, -1, now, nil, now, now}},
		{"thiếu event_name", "23502", "event_name",
			[]any{rejectedID, nil, body, traceparent, 0, now, nil, now, now}},
		{"thiếu body", "23502", "body",
			[]any{rejectedID, "identity.AccountRegistered.v1", nil, traceparent, 0, now, nil, now, now}},
		{"thiếu traceparent", "23502", "traceparent",
			[]any{rejectedID, "identity.AccountRegistered.v1", body, nil, 0, now, nil, now, now}},
		{"thiếu next_attempt_at", "23502", "next_attempt_at",
			[]any{rejectedID, "identity.AccountRegistered.v1", body, traceparent, 0, nil, nil, now, now}},
		{"thiếu created_at", "23502", "created_at",
			[]any{rejectedID, "identity.AccountRegistered.v1", body, traceparent, 0, now, nil, nil, now}},
		{"thiếu updated_at", "23502", "updated_at",
			[]any{rejectedID, "identity.AccountRegistered.v1", body, traceparent, 0, now, nil, now, nil}},
		{"trùng id", "23505", "pk_outbox",
			[]any{firstID, "identity.AccountRegistered.v1", body, traceparent, 0, now, nil, now, now}},
	}
	for _, c := range rejected {
		_, err := conn.Exec(ctx, insert, c.args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) {
			t.Errorf("%s: cần SQLSTATE %s, nhận %v", c.name, c.code, err)
		} else if got := cmp.Or(pgErr.ConstraintName, pgErr.ColumnName); pgErr.Code != c.code || got != c.detail {
			t.Errorf("%s: nhận %s %s, muốn %s %s", c.name, pgErr.Code, got, c.code, c.detail)
		}
	}

	var unsentDef, sentDef string
	if err := conn.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'identity' AND indexname = 'ix_outbox_id_unsent'`).
		Scan(&unsentDef); err != nil {
		t.Fatal(err)
	}
	if want := "CREATE INDEX ix_outbox_id_unsent ON identity.outbox USING btree (id) WHERE (sent_at IS NULL)"; unsentDef != want {
		t.Errorf("ix_outbox_id_unsent = %q, muốn %q", unsentDef, want)
	}
	var oldDef string
	if err := conn.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'identity' AND indexname = 'ix_outbox_next_attempt_at_id'`).
		Scan(&oldDef); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ix_outbox_next_attempt_at_id vẫn còn (%q), muốn đã bỏ; err=%v", oldDef, err)
	}
	if err := conn.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'identity' AND indexname = 'ix_outbox_sent_at'`).
		Scan(&sentDef); err != nil {
		t.Fatal(err)
	}
	if want := "CREATE INDEX ix_outbox_sent_at ON identity.outbox USING btree (sent_at) WHERE (sent_at IS NOT NULL)"; sentDef != want {
		t.Errorf("ix_outbox_sent_at = %q, muốn %q", sentDef, want)
	}

	rows, err := conn.Query(ctx, `SELECT id::text FROM identity.outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{firstID, secondID}) {
		t.Errorf("sau các lần bị từ chối còn %v, muốn hai dòng đầu", ids)
	}

	tag, err := conn.Exec(ctx, `UPDATE identity.outbox SET attempt_count = 1, updated_at = $2 WHERE id = $1`, firstID, now)
	if err != nil {
		t.Fatalf("role app sửa outbox: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Errorf("sửa %d dòng, muốn 1", tag.RowsAffected())
	}
	tag, err = conn.Exec(ctx, `DELETE FROM identity.outbox WHERE id = $1`, firstID)
	if err != nil {
		t.Fatalf("role app xóa outbox: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Errorf("xóa %d dòng, muốn 1", tag.RowsAffected())
	}
}
