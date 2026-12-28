package outbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/httpx"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"

	"uuid"
)

const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"

const createOutbox = `CREATE TABLE identity.outbox (
	id uuid NOT NULL,
	event_name text NOT NULL,
	body jsonb NOT NULL,
	traceparent text NOT NULL,
	attempt_count integer NOT NULL DEFAULT 0,
	next_attempt_at timestamptz NOT NULL,
	sent_at timestamptz,
	created_at timestamptz NOT NULL,
	updated_at timestamptz NOT NULL,
	CONSTRAINT pk_outbox PRIMARY KEY (id)
)`

// setup dựng database, tự tạo bảng outbox trong schema identity bằng role
// migrator và trả pool dùng role identity_app, pool migrator (chủ bảng) cùng
// UnitOfWork trên pool app.
func setup(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool, *uow.UnitOfWork) {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t)

	mig, err := pgxpool.New(ctx, db.MigratorURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mig.Close)
	if _, err := mig.Exec(ctx, createOutbox); err != nil {
		t.Fatalf("tạo bảng outbox: %v", err)
	}

	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, mig, uow.New(pool)
}

type row struct {
	id            uuid.UUID
	event         string
	body          []byte
	traceparent   string
	attemptCount  int32
	nextAttemptAt time.Time
	sentAt        time.Time
	sentNull      bool
	createdAt     time.Time
	updatedAt     time.Time
}

// readRow đọc một dòng outbox duy nhất theo id.
func readRow(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) row {
	t.Helper()
	var r row
	err := pool.QueryRow(context.Background(), `
		SELECT id, event_name, body, traceparent, attempt_count, next_attempt_at,
		       sent_at IS NULL, COALESCE(sent_at, 'epoch'), created_at, updated_at
		FROM identity.outbox WHERE id = $1`, id).Scan(
		&r.id, &r.event, &r.body, &r.traceparent, &r.attemptCount, &r.nextAttemptAt,
		&r.sentNull, &r.sentAt, &r.createdAt, &r.updatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// outboxIDs trả id của mọi dòng outbox, đã sắp theo PostgreSQL.
func outboxIDs(t *testing.T, pool *pgxpool.Pool) []uuid.UUID {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT id FROM identity.outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAddInCommittedTransaction(t *testing.T) {
	pool, _, u := setup(t)
	accountID := uuid.NewV7()
	body := map[string]any{
		"accountId": accountID.String(),
		"kind":      "staff",
		"name":      "Ánh",
	}
	before := time.Now().UTC().Add(-time.Second)
	ctx := httpx.WithTraceparent(context.Background(),
		"00-"+traceID+"-00f067aa0ba902b7-01")
	err := u.Do(ctx, func(ctx context.Context) error {
		return outbox.Add(ctx, "identity.AccountRegistered.v1", body)
	})
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now().UTC().Add(time.Second)

	ids := outboxIDs(t, pool)
	if len(ids) != 1 {
		t.Fatalf("có %d dòng, muốn 1: %v", len(ids), ids)
	}
	r := readRow(t, pool, ids[0])
	if r.event != "identity.AccountRegistered.v1" {
		t.Errorf("event_name = %q, muốn identity.AccountRegistered.v1", r.event)
	}
	var got any
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
	want := map[string]any{"accountId": accountID.String(), "kind": "staff", "name": "Ánh"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s, muốn %v", r.body, want)
	}
	parts := strings.Split(r.traceparent, "-")
	if len(parts) != 4 || parts[0] != "00" || parts[3] != "01" {
		t.Errorf("traceparent = %q, muốn dạng 00-<trace>-<span>-01", r.traceparent)
	}
	if len(parts) == 4 && parts[1] != traceID {
		t.Errorf("traceparent = %q, muốn mang trace của ctx %s", r.traceparent, traceID)
	}
	if !r.sentNull {
		t.Errorf("sent_at = %v, muốn null khi chưa gửi", r.sentAt)
	}
	if r.attemptCount != 0 {
		t.Errorf("attempt_count = %d, muốn 0", r.attemptCount)
	}
	if r.nextAttemptAt.Before(before) || r.nextAttemptAt.After(after) {
		t.Errorf("next_attempt_at = %v, muốn trong khoảng ghi sự kiện", r.nextAttemptAt)
	}
	if r.createdAt.IsZero() || r.updatedAt.IsZero() || !r.createdAt.Equal(r.updatedAt) {
		t.Errorf("created_at/updated_at = %v/%v, muốn bằng nhau và không rỗng", r.createdAt, r.updatedAt)
	}
	if hb := r.id[6] >> 4; hb != 7 {
		t.Errorf("id = %v, muốn UUIDv7 (version nibble %d)", r.id, hb)
	}
}

func TestAddRollbackLeavesNoRow(t *testing.T) {
	pool, _, u := setup(t)
	boom := errors.New("boom")
	// fn ghi sự kiện trong transaction rồi trả boom; uow.Do rollback cùng
	// transaction nên sự kiện không tồn tại.
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := outbox.Add(ctx, "identity.AccountRegistered.v1",
			map[string]any{"kind": "staff"}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if ids := outboxIDs(t, pool); len(ids) != 0 {
		t.Fatalf("sau rollback còn %d dòng, muốn 0: %v", len(ids), ids)
	}
}

func TestAddWithoutTraceMakesValidTraceparent(t *testing.T) {
	pool, _, u := setup(t)
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		return outbox.Add(ctx, "identity.AccountRegistered.v1",
			map[string]any{"kind": "staff", "name": "Đức"})
	}); err != nil {
		t.Fatal(err)
	}
	ids := outboxIDs(t, pool)
	if len(ids) != 1 {
		t.Fatalf("có %d dòng, muốn 1", len(ids))
	}
	r := readRow(t, pool, ids[0])
	parts := strings.Split(r.traceparent, "-")
	if len(parts) != 4 || parts[0] != "00" || parts[3] != "01" {
		t.Fatalf("traceparent = %q", r.traceparent)
	}
	if len(parts[1]) != 32 || parts[1] == strings.Repeat("0", 32) {
		t.Errorf("trace_id = %q, muốn 32 hex không toàn 0", parts[1])
	}
	if len(parts[2]) != 16 || parts[2] == strings.Repeat("0", 16) {
		t.Errorf("span_id = %q, muốn 16 hex không toàn 0", parts[2])
	}
	// Trace sinh mới cho mỗi lần Add: hai sự kiện không trùng traceparent.
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		return outbox.Add(ctx, "identity.AccountRegistered.v1",
			map[string]any{"kind": "staff"})
	}); err != nil {
		t.Fatal(err)
	}
	ids = outboxIDs(t, pool)
	if len(ids) != 2 {
		t.Fatalf("có %d dòng, muốn 2", len(ids))
	}
	tp1 := readRow(t, pool, ids[0]).traceparent
	tp2 := readRow(t, pool, ids[1]).traceparent
	if tp1 == tp2 {
		t.Errorf("hai lần Add cùng traceparent %q", tp1)
	}
}

func TestAddRejectsUnmarshalableBody(t *testing.T) {
	pool, _, u := setup(t)
	err := u.Do(context.Background(), func(ctx context.Context) error {
		return outbox.Add(ctx, "identity.AccountRegistered.v1",
			map[string]any{"ch": make(chan int)})
	})
	if err == nil {
		t.Fatal("body không marshal được phải lỗi")
	}
	// Lỗi phải là lỗi marshal (trước khi chạm DB), không phải lỗi INSERT:
	// body chan không marshal được -> *json.UnsupportedTypeError.
	var ute *json.UnsupportedTypeError
	if !errors.As(err, &ute) {
		t.Fatalf("err = %v, muốn lỗi marshal *json.UnsupportedTypeError", err)
	}
	if ids := outboxIDs(t, pool); len(ids) != 0 {
		t.Fatalf("sau lỗi marshal còn %d dòng, muốn 0", len(ids))
	}
}

func TestAddInsertErrorWrapsPgError(t *testing.T) {
	pool, _, u := setup(t)
	// "Ánh\x00" marshal thành \u0000 trong JSON; jsonb từ chối với 22P05 nên
	// lỗi INSERT phải được bọc outbox: ghi sự kiện và không ghi dòng nào.
	err := u.Do(context.Background(), func(ctx context.Context) error {
		return outbox.Add(ctx, "identity.AccountRegistered.v1",
			map[string]any{"name": "Ánh\x00"})
	})
	if err == nil {
		t.Fatal("body chứa \\u0000 phải lỗi khi ghi jsonb")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "22P05" {
		t.Fatalf("err = %v, muốn *pgconn.PgError 22P05", err)
	}
	if !strings.Contains(err.Error(), "outbox: ghi sự kiện") {
		t.Errorf("err = %v, muốn phần bọc 'outbox: ghi sự kiện'", err)
	}
	if ids := outboxIDs(t, pool); len(ids) != 0 {
		t.Fatalf("sau lỗi INSERT còn %d dòng, muốn 0", len(ids))
	}
}

// insertOutbox chèn một dòng sẵn bằng pool để dựng dữ liệu cho Purge.
func insertOutbox(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, sentAge, createdAge time.Duration, sent bool) {
	t.Helper()
	var sentAt any
	if sent {
		sentAt = time.Now().UTC().Add(-sentAge)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO identity.outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES ($1, 'identity.AccountRegistered.v1', '{"kind":"staff"}'::jsonb, $2, 0, now(), $3, $4, $4)`,
		id, "00-"+traceID+"-00f067aa0ba902b7-01", sentAt, time.Now().UTC().Add(-createdAge)); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeDeletesSentOlderThan7Days(t *testing.T) {
	pool, _, u := setup(t)
	oldSent := uuid.NewV7()
	freshSent := uuid.NewV7()
	neverSent := uuid.NewV7()
	insertOutbox(t, pool, oldSent, 8*24*time.Hour, 8*24*time.Hour, true)
	insertOutbox(t, pool, freshSent, 6*24*time.Hour, 6*24*time.Hour, true)
	insertOutbox(t, pool, neverSent, 0, 30*24*time.Hour, false)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := outbox.Purge(ctx, u); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	got := outboxIDs(t, pool)
	want := []uuid.UUID{freshSent, neverSent}
	// So nội dung hai phần tử còn lại, không chỉ độ dài.
	if len(got) != len(want) {
		t.Fatalf("còn %v, muốn %v", got, want)
	}
	if !slices.Contains(got, freshSent) || !slices.Contains(got, neverSent) {
		t.Fatalf("còn %v, muốn giữ dòng gửi 6 ngày %v và dòng chưa gửi 30 ngày %v", got, freshSent, neverSent)
	}
}

func TestPurgeDeleteErrorKeepsRows(t *testing.T) {
	pool, mig, u := setup(t)
	oldSent := uuid.NewV7()
	insertOutbox(t, pool, oldSent, 8*24*time.Hour, 8*24*time.Hour, true)

	// Thu quyền DELETE của role app qua migrator (chủ bảng): DELETE trong
	// Purge phải lỗi 42501, được bọc, và dòng gửi 8 ngày còn nguyên.
	if _, err := mig.Exec(context.Background(),
		`REVOKE DELETE ON identity.outbox FROM identity_app`); err != nil {
		t.Fatalf("thu quyền DELETE: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := outbox.Purge(ctx, u)
	if err == nil {
		t.Fatal("Purge thiếu quyền DELETE phải lỗi")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("err = %v, muốn *pgconn.PgError 42501", err)
	}
	if !strings.Contains(err.Error(), "outbox: dọn sự kiện đã gửi") {
		t.Errorf("err = %v, muốn phần bọc 'outbox: dọn sự kiện đã gửi'", err)
	}
	if got := outboxIDs(t, pool); !slices.Contains(got, oldSent) {
		t.Fatalf("sau Purge lỗi còn %v, muốn giữ dòng gửi 8 ngày %v", got, oldSent)
	}
}
