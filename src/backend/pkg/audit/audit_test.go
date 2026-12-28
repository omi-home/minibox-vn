package audit_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/audit"
	"minibox/pkg/currentuser"
	"minibox/pkg/httpx"
	"minibox/pkg/uow"

	"uuid"
)

const createAuditLog = `CREATE TABLE identity.audit_log (
	id uuid NOT NULL,
	actor_account_id uuid,
	actor_name text,
	action text NOT NULL,
	target_kind text NOT NULL,
	target_id uuid NOT NULL,
	target_name text NOT NULL,
	before_values text[] NOT NULL DEFAULT '{}',
	after_values text[] NOT NULL DEFAULT '{}',
	trace_id text,
	created_at timestamptz NOT NULL,
	updated_at timestamptz NOT NULL,
	CONSTRAINT pk_audit_log PRIMARY KEY (id)
)`

// setup dựng database, tự tạo bảng audit_log trong schema identity bằng
// MigratorURL và trả pool dùng role identity_app cùng UnitOfWork trên pool đó.
func setup(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork) {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t)

	mig, err := pgxpool.New(ctx, db.MigratorURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	if _, err := mig.Exec(ctx, createAuditLog); err != nil {
		t.Fatalf("tạo bảng audit_log: %v", err)
	}

	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, uow.New(pool)
}

type row struct {
	id            uuid.UUID
	actorID       pgtype.UUID
	actorName     pgtype.Text
	action        string
	targetKind    string
	targetID      uuid.UUID
	targetName    string
	before, after []string
	traceID       pgtype.Text
	createdAt     time.Time
	updatedAt     time.Time
}

func readRow(t *testing.T, pool *pgxpool.Pool) row {
	t.Helper()
	var r row
	err := pool.QueryRow(context.Background(), `
		SELECT id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
		       before_values, after_values, trace_id, created_at, updated_at
		FROM identity.audit_log ORDER BY created_at, id LIMIT 1`).Scan(
		&r.id, &r.actorID, &r.actorName, &r.action, &r.targetKind, &r.targetID, &r.targetName,
		&r.before, &r.after, &r.traceID, &r.createdAt, &r.updatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func countRows(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM identity.audit_log").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// withTrace gắn trace_id bằng đúng đường của httpx.RequestLog: chạy handler
// qua RequestLog với header traceparent rồi lấy context mang trace_id.
func withTrace(t *testing.T, parent context.Context) context.Context {
	t.Helper()
	var got context.Context
	h := httpx.RequestLog(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Context()
	}))
	req := httptest.NewRequest("GET", "/", nil).WithContext(parent)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got == nil {
		t.Fatal("RequestLog chưa chạy handler")
	}
	return got
}

func TestWriteFullColumns(t *testing.T) {
	pool, u := setup(t)
	actorID := uuid.NewV7()
	targetID := uuid.NewV7()
	entry := audit.Entry{
		Action: "staff_locked",
		Actor: &audit.Party{
			Kind: "account",
			ID:   actorID,
			Name: "Chủ shop",
		},
		Target: audit.Party{
			Kind: "account",
			ID:   targetID,
			Name: "Nhân viên A",
		},
		Before: []string{"active"},
		After:  []string{"locked"},
	}
	otherID := uuid.NewV7()
	ctx := audit.WithActorName(context.Background(), "Người khác")
	ctx = currentuser.With(ctx, currentuser.User{ID: otherID, Kind: "staff"})
	ctx = withTrace(t, ctx)
	if err := u.Do(ctx, func(ctx context.Context) error {
		return audit.Writer{}.Write(ctx, entry)
	}); err != nil {
		t.Fatal(err)
	}

	r := readRow(t, pool)
	if r.action != "staff_locked" || r.targetKind != "account" || r.targetID != targetID || r.targetName != "Nhân viên A" {
		t.Errorf("đối tượng/actions = %+v", r)
	}
	if !r.actorID.Valid || r.actorID.Bytes != [16]byte(actorID) {
		t.Errorf("actor_account_id = %+v, muốn Entry.Actor %v thắng currentuser %v", r.actorID, actorID, otherID)
	}
	if !r.actorName.Valid || r.actorName.String != "Chủ shop" {
		t.Errorf("actor_name = %+v, muốn Entry.Actor.Name Chủ shop thắng WithActorName", r.actorName)
	}
	if !reflect.DeepEqual(r.before, entry.Before) || !reflect.DeepEqual(r.after, entry.After) {
		t.Errorf("before/after = %v/%v, muốn %v/%v", r.before, r.after, entry.Before, entry.After)
	}
	if !r.traceID.Valid || r.traceID.String != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace_id = %+v, muốn traceparent từ httpx.TraceID", r.traceID)
	}
	if r.createdAt.IsZero() || !r.createdAt.Equal(r.updatedAt) {
		t.Errorf("created_at/updated_at = %v/%v, muốn bằng nhau và không rỗng", r.createdAt, r.updatedAt)
	}
	if r.id == (uuid.UUID{}) {
		t.Error("id rỗng")
	}
}

func TestWriteActorFromCurrentUser(t *testing.T) {
	pool, u := setup(t)
	actorID := uuid.NewV7()
	targetID := uuid.NewV7()
	ctx := currentuser.With(context.Background(), currentuser.User{
		ID:   actorID,
		Kind: "staff",
	})
	ctx = audit.WithActorName(ctx, "Chủ shop")
	if err := u.Do(ctx, func(ctx context.Context) error {
		return audit.Writer{}.Write(ctx, audit.Entry{
			Action: "role_changed",
			Target: audit.Party{Kind: "role", ID: targetID, Name: "Nhân viên kho"},
		})
	}); err != nil {
		t.Fatal(err)
	}

	r := readRow(t, pool)
	if !r.actorID.Valid || r.actorID.Bytes != [16]byte(actorID) {
		t.Errorf("actor_account_id = %+v, muốn lấy từ currentuser %v", r.actorID, actorID)
	}
	if !r.actorName.Valid || r.actorName.String != "Chủ shop" {
		t.Errorf("actor_name = %+v, muốn Chủ shop từ WithActorName", r.actorName)
	}
}

func TestWriteNoActorIsNull(t *testing.T) {
	pool, u := setup(t)
	targetID := uuid.NewV7()
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		return audit.Writer{}.Write(ctx, audit.Entry{
			Action: "login_failed",
			Target: audit.Party{Kind: "account", ID: targetID, Name: "Nhân viên B"},
		})
	}); err != nil {
		t.Fatal(err)
	}

	r := readRow(t, pool)
	if r.actorID.Valid {
		t.Errorf("actor_account_id = %+v, muốn null khi không có Actor và không có currentuser", r.actorID)
	}
	if r.actorName.Valid {
		t.Errorf("actor_name = %+v, muốn null", r.actorName)
	}
	if r.traceID.Valid {
		t.Errorf("trace_id = %+v, muốn null khi chưa qua httpx.RequestLog", r.traceID)
	}
	if !reflect.DeepEqual(r.before, []string{}) || !reflect.DeepEqual(r.after, []string{}) {
		t.Errorf("before/after = %v/%v, muốn {} khi Entry nil", r.before, r.after)
	}
}

func TestWriteRollbackLeavesNoRow(t *testing.T) {
	pool, u := setup(t)
	targetID := uuid.NewV7()
	boom := errors.New("boom")
	w := audit.Writer{}
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := w.Write(ctx, audit.Entry{
			Action: "staff_created",
			Target: audit.Party{Kind: "account", ID: targetID, Name: "Nhân viên C"},
		}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if n := countRows(t, pool); n != 0 {
		t.Fatalf("count = %d, muốn 0 sau rollback", n)
	}
}
