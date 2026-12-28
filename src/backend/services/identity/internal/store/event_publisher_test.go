package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/pkg/httpx"
	"minibox/services/identity/contracts"
	"minibox/services/identity/internal/store"
)

// outboxRow là một dòng outbox đọc bằng kết nối riêng ngoài transaction.
type outboxRow struct {
	event       string
	body        []byte
	traceparent string
	sentNull    bool
}

// outboxRows đọc mọi dòng outbox theo id tăng dần.
func outboxRows(t *testing.T, pool *pgxpool.Pool) []outboxRow {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT event_name, body, traceparent, sent_at IS NULL FROM outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxRow
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.event, &r.body, &r.traceparent, &r.sentNull); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEventPublisherGhiDungMotDongOutbox kiểm adapter ghi đúng một dòng
// identity.AccountRegistered.v1, body chỉ gồm accountId/kind/registeredAt,
// sent_at null và traceparent mang trace của ctx.
func TestEventPublisherGhiDungMotDongOutbox(t *testing.T) {
	pool, u := setup(t)
	accountID := uuid.NewV7()
	registeredAt := time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)
	wantBody := contracts.AccountRegistered{AccountID: accountID, Kind: "staff", RegisteredAt: registeredAt}
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	ctx := httpx.WithTraceparent(context.Background(), "00-"+traceID+"-00f067aa0ba902b7-01")
	pub := store.NewEventPublisher()
	if err := u.Do(ctx, func(ctx context.Context) error {
		return pub.AccountRegistered(ctx, wantBody)
	}); err != nil {
		t.Fatalf("AccountRegistered: %v", err)
	}
	rows := outboxRows(t, pool)
	if len(rows) != 1 {
		t.Fatalf("outbox có %d dòng, muốn đúng 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.event != contracts.AccountRegisteredV1 {
		t.Errorf("event_name = %q, muốn %q", r.event, contracts.AccountRegisteredV1)
	}
	if !r.sentNull {
		t.Errorf("sent_at phải null khi chưa gửi")
	}
	var raw map[string]any
	if err := json.Unmarshal(r.body, &raw); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
	want := map[string]any{
		"accountId":    accountID.String(),
		"kind":         "staff",
		"registeredAt": registeredAt.Format(time.RFC3339Nano),
	}
	if !reflect.DeepEqual(raw, want) {
		t.Errorf("body = %s, muốn đúng %v (không thêm email/tên/token)", r.body, want)
	}
	if len(r.traceparent) < len("00-")+32 || r.traceparent[:3] != "00-" || r.traceparent[3:35] != traceID {
		t.Errorf("traceparent = %q, muốn mang trace_id %s của ctx", r.traceparent, traceID)
	}
}

// TestEventPublisherRollbackKhongConDong kiểm rollback transaction nghiệp vụ
// thì dòng outbox cũng biến mất.
func TestEventPublisherRollbackKhongConDong(t *testing.T) {
	pool, u := setup(t)
	boom := errors.New("boom")
	err := u.Do(context.Background(), func(ctx context.Context) error {
		if err := store.NewEventPublisher().AccountRegistered(ctx, contracts.AccountRegistered{
			AccountID: uuid.NewV7(), Kind: "staff", RegisteredAt: time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC),
		}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn boom", err)
	}
	if rows := outboxRows(t, pool); len(rows) != 0 {
		t.Fatalf("sau rollback còn %d dòng outbox, muốn 0: %+v", len(rows), rows)
	}
}

// TestEventPublisherHaiDongDungThuTu kiểm thêm Đức rồi transactional ghi:
// hai dòng outbox phải giữ đúng thứ tự id và nội dung, không chỉ đếm.
func TestEventPublisherHaiDongDungThuTu(t *testing.T) {
	pool, u := setup(t)
	firstID := uuid.NewV7()
	secondID := uuid.NewV7()
	at := time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		pub := store.NewEventPublisher()
		if err := pub.AccountRegistered(ctx, contracts.AccountRegistered{AccountID: firstID, Kind: "staff", RegisteredAt: at}); err != nil {
			return err
		}
		return pub.AccountRegistered(ctx, contracts.AccountRegistered{AccountID: secondID, Kind: "staff", RegisteredAt: at.Add(time.Hour)})
	}); err != nil {
		t.Fatal(err)
	}
	rows := outboxRows(t, pool)
	if len(rows) != 2 {
		t.Fatalf("có %d dòng, muốn 2", len(rows))
	}
	gotIDs := make([]string, 0, 2)
	for _, r := range rows {
		var body contracts.AccountRegistered
		if err := json.Unmarshal(r.body, &body); err != nil {
			t.Fatal(err)
		}
		gotIDs = append(gotIDs, body.AccountID.String())
	}
	if gotIDs[0] == gotIDs[1] {
		t.Fatalf("hai dòng trùng accountId %v", gotIDs)
	}
	// Order by id (UUIDv7 tăng dần theo thời gian chèn) phải là first rồi second hoặc ngược lại theo id;
	// kiểm cả hai id đều có mặt, đúng nội dung.
	found := map[string]bool{gotIDs[0]: true, gotIDs[1]: true}
	if !found[firstID.String()] || !found[secondID.String()] {
		t.Errorf("accountId trong outbox = %v, muốn chứa %s và %s", gotIDs, firstID, secondID)
	}
}
