package database_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/internal/pgtest"
	"minibox/pkg/migrate"
	"minibox/templates/service/database"

	identdb "minibox/services/identity/database"
)

func TestStateMatchesMigrations(t *testing.T) {
	pgtest.AssertState(t, "sample", os.DirFS("."))
}

// migratedDB tạo một database mới đã áp hết migration của sample và trả kết
// nối app của sample cùng database của test.
func migratedDB(t *testing.T) (*pgtest.DB, *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t, "sample")

	sampleScripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", sampleScripts); err != nil {
		t.Fatalf("migrate sample: %v", err)
	}

	conn, err := pgx.Connect(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return db, conn
}

// requireSQLState kiểm err mang đúng SQLSTATE code.
func requireSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("cần SQLSTATE %s, nhận %v", code, err)
	}
	if pgErr.Code != code {
		t.Errorf("cần SQLSTATE %s, nhận %s (%v)", code, pgErr.Code, err)
	}
}

// columnInfo là một cột trong information_schema.columns: tên cột, udt_name
// (kiểu nội bộ, phân biệt text[] với integer[]) và is_nullable.
type columnInfo struct {
	name, udtName, nullable string
}

// tableColumns đọc cột của một bảng theo thứ tự khai báo qua information_schema.
func tableColumns(t *testing.T, conn *pgx.Conn, schema, table string) []columnInfo {
	t.Helper()
	ctx := context.Background()
	rows, err := conn.Query(ctx, `SELECT column_name::text, udt_name::text, is_nullable::text
		FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2
		ORDER BY ordinal_position`, schema, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []columnInfo
	for rows.Next() {
		var c columnInfo
		if err := rows.Scan(&c.name, &c.udtName, &c.nullable); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// rowCount đếm số dòng trong một bảng thuộc schema sample.
func rowCount(t *testing.T, conn *pgx.Conn, table string) int64 {
	t.Helper()
	var n int64
	if err := conn.QueryRow(context.Background(),
		`SELECT count(*) FROM sample.`+pgx.Identifier{table}.Sanitize()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAuditLogAppendOnly(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)

	var auditID string
	err := conn.QueryRow(ctx, `INSERT INTO sample.audit_log
		(id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
		 trace_id, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, 'Ánh', 'sample_item_created', 'sample_item', $2, 'Đức', 'trace-sample-1', now(), now())
		RETURNING id::text`,
		"00000000-0000-0000-0000-0000000000aa", "00000000-0000-0000-0000-0000000000bb").Scan(&auditID)
	if err != nil {
		t.Fatalf("ghi nhật ký: %v", err)
	}

	var actorName, action, targetName, traceID string
	err = conn.QueryRow(ctx, `SELECT actor_name, action, target_name, trace_id
		FROM sample.audit_log WHERE id = $1`, auditID).
		Scan(&actorName, &action, &targetName, &traceID)
	if err != nil {
		t.Fatalf("đọc nhật ký: %v", err)
	}
	if actorName != "Ánh" || action != "sample_item_created" || targetName != "Đức" || traceID != "trace-sample-1" {
		t.Errorf("dòng nhật ký lệch: actor=%s action=%s target=%s trace=%s",
			actorName, action, targetName, traceID)
	}

	_, err = conn.Exec(ctx, `UPDATE sample.audit_log SET action = 'forged' WHERE id = $1`, auditID)
	requireSQLState(t, err, "42501")

	_, err = conn.Exec(ctx, `DELETE FROM sample.audit_log WHERE id = $1`, auditID)
	requireSQLState(t, err, "42501")

	var still string
	err = conn.QueryRow(ctx, `SELECT action FROM sample.audit_log WHERE id = $1`, auditID).Scan(&still)
	if err != nil {
		t.Fatalf("dòng nhật ký biến mất sau UPDATE/DELETE bị chặn: %v", err)
	}
	if still != "sample_item_created" {
		t.Errorf("action sau khi bị chặn UPDATE = %s, muốn sample_item_created", still)
	}
}

func TestSampleItemNameCheck(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)

	const insert = `INSERT INTO sample.sample_item
		(id, name, version, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, 1, now(), now())`
	repeat := func(n int) string { return strings.Repeat("Á", n) }
	cases := []struct {
		name string
		ok   bool
		val  string
	}{
		{"tên hợp lệ có dấu", true, "Hộp Ánh"},
		{"một ký tự", true, "Đ"},
		{"đúng 100 ký tự", true, repeat(100)},
		{"tên rỗng", false, ""},
		{"tên 101 ký tự", false, repeat(101)},
	}
	for _, c := range cases {
		_, err := conn.Exec(ctx, insert, c.val)
		if c.ok && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if !c.ok {
			requireSQLState(t, err, "23514")
		}
	}

	if count := rowCount(t, conn, "sample_item"); count != 3 {
		t.Errorf("số dòng sau các lần bị từ chối = %d, muốn 3", count)
	}
}

func TestKnownAccountKindCheck(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)
	now := time.Now()

	if _, err := conn.Exec(ctx, `INSERT INTO sample.known_account
		(id, kind, registered_at, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', $1, $1, $1)`, now); err != nil {
		t.Fatalf("ghi known_account hợp lệ: %v", err)
	}

	_, err := conn.Exec(ctx, `INSERT INTO sample.known_account
		(id, kind, registered_at, created_at, updated_at)
		VALUES (gen_random_uuid(), 'admin', $1, $1, $1)`, now)
	requireSQLState(t, err, "23514")

	if count := rowCount(t, conn, "known_account"); count != 1 {
		t.Errorf("số dòng known_account sau khi bị từ chối = %d, muốn 1 (chỉ dòng hợp lệ)", count)
	}
}

func TestOutboxAttemptCountCheck(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)
	now := time.Now()
	traceparent := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	const insert = `INSERT INTO sample.outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES (gen_random_uuid(), 'sample.SampleItemCreated.v1', '{}'::jsonb, $1, $2, $3, NULL, $3, $3)`
	if _, err := conn.Exec(ctx, insert, traceparent, 0, now); err != nil {
		t.Fatalf("ghi outbox hợp lệ: %v", err)
	}

	_, err := conn.Exec(ctx, insert, traceparent, -1, now)
	requireSQLState(t, err, "23514")

	if count := rowCount(t, conn, "outbox"); count != 1 {
		t.Errorf("số dòng outbox sau khi bị từ chối = %d, muốn 1 (chỉ dòng hợp lệ)", count)
	}
}

func TestIdempotencyKeyUniqueAccountRequest(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)
	now := time.Now()

	const insert = `INSERT INTO sample.idempotency_key
		(id, account_id, request_key, request_hash, response_body, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $3, NULL, $4, $4)`
	const (
		accountID  = "00000000-0000-0000-0000-0000000000aa"
		otherID    = "00000000-0000-0000-0000-0000000000ab"
		requestKey = "00000000-0000-0000-0000-0000000000bb"
	)
	if _, err := conn.Exec(ctx, insert, accountID, requestKey, []byte{1}, now); err != nil {
		t.Fatalf("ghi khóa đầu tiên: %v", err)
	}
	// Cùng request_key ở tài khoản khác được phép (khóa tính riêng theo tài khoản).
	if _, err := conn.Exec(ctx, insert, otherID, requestKey, []byte{1}, now); err != nil {
		t.Fatalf("cùng request_key ở tài khoản khác: %v", err)
	}

	_, err := conn.Exec(ctx, insert, accountID, requestKey, []byte{2}, now)
	requireSQLState(t, err, "23505")

	if count := rowCount(t, conn, "idempotency_key"); count != 2 {
		t.Errorf("số dòng idempotency_key sau khi bị từ chối = %d, muốn 2 (chỉ hai dòng hợp lệ)", count)
	}
}

func TestInboxRejectsDuplicateID(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)
	now := time.Now()
	messageID := "00000000-0000-0000-0000-0000000000cc"

	const insert = `INSERT INTO sample.inbox
		(id, event_name, created_at, updated_at) VALUES ($1, 'identity.AccountRegistered.v1', $2, $2)`
	if _, err := conn.Exec(ctx, insert, messageID, now); err != nil {
		t.Fatalf("ghi inbox đầu tiên: %v", err)
	}

	_, err := conn.Exec(ctx, insert, messageID, now)
	if err == nil {
		t.Fatal("trùng id inbox phải bị từ chối (khóa chính)")
	}
	requireSQLState(t, err, "23505")

	if count := rowCount(t, conn, "inbox"); count != 1 {
		t.Errorf("số dòng inbox sau khi bị từ chối = %d, muốn 1 (chỉ dòng hợp lệ)", count)
	}
}

func TestColumnsMatchIdentity(t *testing.T) {
	ctx := context.Background()
	db, conn := migratedDB(t)

	// sample_app không thấy bảng của schema khác nên thông tin cột của identity
	// đọc qua kết nối admin; migration identity chỉ áp trong test này.
	identityScripts, err := fs.Sub(identdb.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", identityScripts); err != nil {
		t.Fatalf("migrate identity: %v", err)
	}
	admin, err := pgx.Connect(ctx, db.AdminURL())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)

	for _, table := range []string{"audit_log", "idempotency_key", "outbox"} {
		sampleCols := tableColumns(t, conn, "sample", table)
		identityCols := tableColumns(t, admin, "identity", table)
		if !slices.Equal(sampleCols, identityCols) {
			t.Errorf("cột của %s lệch giữa sample và identity:\n sample:   %v\n identity: %v",
				table, sampleCols, identityCols)
		}
	}
}

func TestSampleItemAndKnownAccountColumns(t *testing.T) {
	ctx := context.Background()
	_, conn := migratedDB(t)

	wantSampleItem := []columnInfo{
		{"id", "uuid", "NO"},
		{"name", "text", "NO"},
		{"version", "int4", "NO"},
		{"created_at", "timestamptz", "NO"},
		{"updated_at", "timestamptz", "NO"},
	}
	if got := tableColumns(t, conn, "sample", "sample_item"); !slices.Equal(got, wantSampleItem) {
		t.Errorf("cột sample_item = %v, muốn %v", got, wantSampleItem)
	}

	wantInbox := []columnInfo{
		{"id", "uuid", "NO"},
		{"event_name", "text", "NO"},
		{"created_at", "timestamptz", "NO"},
		{"updated_at", "timestamptz", "NO"},
	}
	if got := tableColumns(t, conn, "sample", "inbox"); !slices.Equal(got, wantInbox) {
		t.Errorf("cột inbox = %v, muốn %v", got, wantInbox)
	}

	wantKnown := []columnInfo{
		{"id", "uuid", "NO"},
		{"kind", "text", "NO"},
		{"registered_at", "timestamptz", "NO"},
		{"created_at", "timestamptz", "NO"},
		{"updated_at", "timestamptz", "NO"},
	}
	if got := tableColumns(t, conn, "sample", "known_account"); !slices.Equal(got, wantKnown) {
		t.Errorf("cột known_account = %v, muốn %v", got, wantKnown)
	}

	// Index trên created_at của inbox dùng để dọn dòng quá hạn.
	var def string
	err := conn.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
		WHERE schemaname = 'sample' AND indexname = 'ix_inbox_created_at'`).Scan(&def)
	if err != nil {
		t.Fatalf("index ix_inbox_created_at: %v", err)
	}
	if want := "CREATE INDEX ix_inbox_created_at ON sample.inbox USING btree (created_at)"; def != want {
		t.Errorf("ix_inbox_created_at = %q, muốn %q", def, want)
	}

	// sample_app ghi, sửa, xóa được sample_item, inbox, known_account, outbox,
	// idempotency_key; idempotency_key không có khóa ngoại tới account lạ.
	var itemID string
	err = conn.QueryRow(ctx, `INSERT INTO sample.sample_item
		(id, name, version, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, 1, now(), now()) RETURNING id::text`, "Đức").Scan(&itemID)
	if err != nil {
		t.Fatalf("ghi sample_item: %v", err)
	}
	tag, err := conn.Exec(ctx, `UPDATE sample.sample_item SET version = 2, updated_at = now() WHERE id = $1`, itemID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Errorf("sửa sample_item: %v (rows=%d)", err, tag.RowsAffected())
	}
	tag, err = conn.Exec(ctx, `DELETE FROM sample.sample_item WHERE id = $1`, itemID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Errorf("xóa sample_item: %v (rows=%d)", err, tag.RowsAffected())
	}

	now := time.Now()
	messageID := "00000000-0000-0000-0000-0000000000cc"
	if _, err := conn.Exec(ctx, `INSERT INTO sample.inbox
		(id, event_name, created_at, updated_at) VALUES ($1, 'identity.AccountRegistered.v1', $2, $2)`,
		messageID, now); err != nil {
		t.Fatalf("ghi inbox: %v", err)
	}
	tag, err = conn.Exec(ctx, `DELETE FROM sample.inbox WHERE id = $1`, messageID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Errorf("xóa inbox: %v (rows=%d)", err, tag.RowsAffected())
	}

	accountID := "00000000-0000-0000-0000-0000000000dd"
	if _, err := conn.Exec(ctx, `INSERT INTO sample.known_account
		(id, kind, registered_at, created_at, updated_at)
		VALUES ($1, 'staff', $2, $2, $2)`, accountID, now); err != nil {
		t.Fatalf("ghi known_account: %v", err)
	}
	tag, err = conn.Exec(ctx, `DELETE FROM sample.known_account WHERE id = $1`, accountID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Errorf("xóa known_account: %v (rows=%d)", err, tag.RowsAffected())
	}

	if _, err := conn.Exec(ctx, `INSERT INTO sample.outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES (gen_random_uuid(), 'sample.SampleItemCreated.v1', '{}'::jsonb, $1, 0, now(), NULL, now(), now())`,
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"); err != nil {
		t.Fatalf("ghi outbox: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO sample.idempotency_key
		(id, account_id, request_key, request_hash, response_body, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, gen_random_uuid(), $2, NULL, now(), now())`,
		accountID, []byte{1}); err != nil {
		t.Fatalf("ghi idempotency_key với account ngoài schema: %v", err)
	}
}
