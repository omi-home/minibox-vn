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

// migratedDB tạo một database mới với cả schema sample và schema identity đã
// áp hết migration, rồi trả kết nối app của sample và kết nối admin (superuser)
// để đọc information_schema của schema identity, vì sample_app không thấy bảng
// của schema khác.
func migratedDB(t *testing.T) (*pgtest.DB, *pgx.Conn, *pgx.Conn) {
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
	identityScripts, err := fs.Sub(identdb.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	// sample_app không thấy bảng của schema khác nên thông tin cột của identity
	// đọc qua kết nối admin bên dưới.
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", identityScripts); err != nil {
		t.Fatalf("migrate identity: %v", err)
	}
	admin, err := pgx.Connect(ctx, db.AdminURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })

	conn, err := pgx.Connect(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return db, conn, admin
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

func TestAuditLogAppendOnly(t *testing.T) {
	ctx := context.Background()
	_, conn, _ := migratedDB(t)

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
	_, conn, _ := migratedDB(t)

	const insert = `INSERT INTO sample.sample_item
		(id, name, version, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, 1, now(), now())`
	repeat := func(n int) string { return strings.Repeat("Á", n) }
	cases := []struct {
		name string
		ok   bool
	}{
		{"tên hợp lệ có dấu", true},
		{"một ký tự", true},
		{"đúng 100 ký tự", true},
		{"tên rỗng", false},
		{"tên 101 ký tự", false},
	}
	names := []string{"Hộp Ánh", "Đ", repeat(100), "", repeat(101)}
	for i, c := range cases {
		_, err := conn.Exec(ctx, insert, names[i])
		if c.ok && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if !c.ok {
			requireSQLState(t, err, "23514")
		}
	}

	var count int64
	err := conn.QueryRow(ctx, `SELECT count(*) FROM sample.sample_item`).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("số dòng sau các lần bị từ chối = %d, muốn 3", count)
	}
}

func TestColumnsMatchIdentity(t *testing.T) {
	ctx := context.Background()
	_, conn, admin := migratedDB(t)

	type colKey struct{ name, typ string }
	columns := func(c *pgx.Conn, schema, table string) []colKey {
		t.Helper()
		rows, err := c.Query(ctx, `SELECT column_name::text, data_type::text
			FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2
			ORDER BY ordinal_position`, schema, table)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []colKey
		for rows.Next() {
			var c colKey
			if err := rows.Scan(&c.name, &c.typ); err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	for _, table := range []string{"audit_log", "idempotency_key", "outbox"} {
		sampleCols := columns(conn, "sample", table)
		identityCols := columns(admin, "identity", table)
		if !slices.Equal(sampleCols, identityCols) {
			t.Errorf("cột của %s lệch giữa sample và identity:\n sample:   %v\n identity: %v",
				table, sampleCols, identityCols)
		}
	}
}

func TestSampleItemAndKnownAccountColumns(t *testing.T) {
	ctx := context.Background()
	_, conn, _ := migratedDB(t)

	type col struct {
		name, typ string
		nullable  string
	}
	query := func(schema, table string) []col {
		t.Helper()
		rows, err := conn.Query(ctx, `SELECT column_name::text, data_type::text, is_nullable::text
			FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2
			ORDER BY ordinal_position`, schema, table)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []col
		for rows.Next() {
			var c col
			if err := rows.Scan(&c.name, &c.typ, &c.nullable); err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	wantSampleItem := []col{
		{"id", "uuid", "NO"},
		{"name", "text", "NO"},
		{"version", "integer", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
		{"updated_at", "timestamp with time zone", "NO"},
	}
	if got := query("sample", "sample_item"); !slices.Equal(got, wantSampleItem) {
		t.Errorf("cột sample_item = %v, muốn %v", got, wantSampleItem)
	}

	wantInbox := []col{
		{"id", "uuid", "NO"},
		{"event_name", "text", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
		{"updated_at", "timestamp with time zone", "NO"},
	}
	if got := query("sample", "inbox"); !slices.Equal(got, wantInbox) {
		t.Errorf("cột inbox = %v, muốn %v", got, wantInbox)
	}

	wantKnown := []col{
		{"id", "uuid", "NO"},
		{"kind", "text", "NO"},
		{"registered_at", "timestamp with time zone", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
		{"updated_at", "timestamp with time zone", "NO"},
	}
	if got := query("sample", "known_account"); !slices.Equal(got, wantKnown) {
		t.Errorf("cột known_account = %v, muốn %v", got, wantKnown)
	}

	tests := []struct{ name, sql, want string }{
		{"index inbox created_at", `SELECT indexdef FROM pg_indexes
			WHERE schemaname = 'sample' AND indexname = 'ix_inbox_created_at'`,
			"CREATE INDEX ix_inbox_created_at ON sample.inbox USING btree (created_at)"},
	}
	for _, tc := range tests {
		var def string
		if err := conn.QueryRow(ctx, tc.sql).Scan(&def); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if def != tc.want {
			t.Errorf("%s = %q, muốn %q", tc.name, def, tc.want)
		}
	}

	// sample_app ghi, sửa, xóa được sample_item, inbox, known_account, outbox,
	// idempotency_key; idempotency_key không có khóa ngoại tới account lạ.
	var itemID string
	err := conn.QueryRow(ctx, `INSERT INTO sample.sample_item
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
	if _, err := conn.Exec(ctx, `INSERT INTO sample.inbox
		(id, event_name, created_at, updated_at) VALUES ($1, 'identity.AccountRegistered.v1', $2, $2)`,
		messageID, now); err == nil {
		t.Error("trùng id inbox phải bị từ chối (khóa chính)")
	} else {
		requireSQLState(t, err, "23505")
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
