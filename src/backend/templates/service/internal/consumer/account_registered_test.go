// Khi chép mẫu: thay sự kiện và dữ liệu mong đợi bằng của consumer mới.

package consumer_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/audit"
	"minibox/pkg/inbox"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/app"
	"minibox/templates/service/internal/app/command"
	"minibox/templates/service/internal/consumer"
	"minibox/templates/service/internal/store"
)

const (
	testEvent       = "identity.AccountRegistered.v1"
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testTraceparent = "00-" + testTraceID + "-00f067aa0ba902b7-01"
)

// env là schema sample đã migrate cho consumer.
type env struct {
	pool *pgxpool.Pool
	tx   *uow.UnitOfWork
}

// setup dựng database đã migrate schema sample và pool của role sample_app.
func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatalf("migrate sample: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &env{pool: pool, tx: uow.New(pool)}
}

// processor tạo Processor thật gắn handler consumer với repo và nhật ký thật.
func (e *env) processor() *inbox.Processor {
	h := command.NewRememberAccount(store.NewKnownAccountRepo(e.pool), audit.Writer{})
	return inbox.NewProcessor(e.tx, e.pool.Ping, map[string]inbox.Handler{
		identcontracts.AccountRegisteredV1: consumer.AccountRegistered(h),
	})
}

// bodyOf mã hóa sự kiện thành JSON như phía gửi.
func bodyOf(t *testing.T, e identcontracts.AccountRegistered) []byte {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// knownRow là một dòng known_account.
type knownRow struct {
	id   uuid.UUID
	kind string
	at   time.Time
}

// knownRows đọc mọi dòng known_account theo id.
func (e *env) knownRows(t *testing.T) []knownRow {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT id, kind, registered_at FROM known_account ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []knownRow
	for rows.Next() {
		var r knownRow
		if err := rows.Scan(&r.id, &r.kind, &r.at); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// auditRow là một dòng audit_log của known_account.
type auditRow struct {
	action     string
	targetKind string
	targetID   uuid.UUID
	actorNull  bool
	traceID    string
}

// auditRows đọc mọi dòng nhật ký known_account_remembered theo target_id.
func (e *env) auditRows(t *testing.T) []auditRow {
	t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT action, target_kind, target_id, actor_account_id IS NULL, coalesce(trace_id, '')
		 FROM audit_log WHERE action = $1 ORDER BY target_id`, app.ActionKnownAccountRemembered)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.action, &r.targetKind, &r.targetID, &r.actorNull, &r.traceID); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// counts trả số dòng known_account, inbox và audit_log.
func (e *env) counts(t *testing.T) (known, inboxN, audits int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM known_account),
		(SELECT count(*) FROM inbox), (SELECT count(*) FROM audit_log)`).Scan(&known, &inboxN, &audits); err != nil {
		t.Fatal(err)
	}
	return known, inboxN, audits
}

// TestQueueName kiểm tên queue đúng hợp đồng sample.account-registered.
func TestQueueName(t *testing.T) {
	if consumer.QueueName != "sample.account-registered" {
		t.Errorf("QueueName = %q, muốn sample.account-registered", consumer.QueueName)
	}
	if identcontracts.AccountRegisteredV1 != "identity.AccountRegistered.v1" {
		t.Errorf("AccountRegisteredV1 = %q, muốn identity.AccountRegistered.v1", identcontracts.AccountRegisteredV1)
	}
}

// TestAccountRegisteredHaiSuKien kiểm hai sự kiện lưu đúng hai tài khoản và hai dòng nhật ký mang trace của message, không có người thực hiện.
func TestAccountRegisteredHaiSuKien(t *testing.T) {
	e := setup(t)
	p := e.processor()
	ctx := context.Background()
	firstID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	secondID := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	firstAt := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	secondAt := firstAt.Add(2 * time.Hour)
	msgs := []inbox.Message{
		{ID: firstID, Event: testEvent, Body: bodyOf(t, identcontracts.AccountRegistered{AccountID: firstID, Kind: "staff", RegisteredAt: firstAt}), Traceparent: testTraceparent},
		{ID: secondID, Event: testEvent, Body: bodyOf(t, identcontracts.AccountRegistered{AccountID: secondID, Kind: "customer", RegisteredAt: secondAt}), Traceparent: testTraceparent},
	}
	for _, m := range msgs {
		if err := p.Process(ctx, m); err != nil {
			t.Fatalf("Process %s: %v", m.ID, err)
		}
	}
	got := e.knownRows(t)
	if len(got) != 2 {
		t.Fatalf("known_account có %d dòng, muốn 2: %+v", len(got), got)
	}
	byID := map[uuid.UUID]knownRow{}
	for _, r := range got {
		byID[r.id] = r
	}
	if r := byID[firstID]; r.kind != "staff" || !r.at.Equal(firstAt) {
		t.Errorf("dòng %s = %+v, muốn staff lúc %v", firstID, r, firstAt)
	}
	if r := byID[secondID]; r.kind != "customer" || !r.at.Equal(secondAt) {
		t.Errorf("dòng %s = %+v, muốn customer lúc %v", secondID, r, secondAt)
	}
	audits := e.auditRows(t)
	if len(audits) != 2 {
		t.Fatalf("audit_log có %d dòng, muốn 2: %+v", len(audits), audits)
	}
	for _, a := range audits {
		if a.action != "known_account_remembered" || a.targetKind != "known_account" || !a.actorNull || a.traceID != testTraceID {
			t.Errorf("nhật ký = %+v, muốn known_account_remembered/known_account actor null trace %s", a, testTraceID)
		}
	}
}

// TestAccountRegisteredGuiLaiMotID kiểm gửi lại cùng message id không thêm dòng known_account hay nhật ký.
func TestAccountRegisteredGuiLaiMotID(t *testing.T) {
	e := setup(t)
	p := e.processor()
	ctx := context.Background()
	msgID := uuid.NewV7()
	accountID := uuid.NewV7()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	m := inbox.Message{ID: msgID, Event: testEvent, Traceparent: testTraceparent,
		Body: bodyOf(t, identcontracts.AccountRegistered{AccountID: accountID, Kind: "staff", RegisteredAt: at})}
	if err := p.Process(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := p.Process(ctx, m); err != nil {
		t.Fatalf("gửi lại cùng id: %v", err)
	}
	known, inboxN, audits := e.counts(t)
	if known != 1 || inboxN != 1 || audits != 1 {
		t.Errorf("known_account/inbox/audit_log = %d/%d/%d, muốn 1/1/1 sau khi gửi lại", known, inboxN, audits)
	}
}

// TestAccountRegisteredHaiMessageCungTaiKhoan kiểm hai message khác id cho cùng tài khoản chỉ còn một dòng known_account.
func TestAccountRegisteredHaiMessageCungTaiKhoan(t *testing.T) {
	e := setup(t)
	p := e.processor()
	ctx := context.Background()
	accountID := uuid.NewV7()
	firstAt := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	secondAt := firstAt.Add(time.Hour)
	for _, m := range []inbox.Message{
		{ID: uuid.NewV7(), Event: testEvent, Traceparent: testTraceparent,
			Body: bodyOf(t, identcontracts.AccountRegistered{AccountID: accountID, Kind: "staff", RegisteredAt: firstAt})},
		{ID: uuid.NewV7(), Event: testEvent, Traceparent: testTraceparent,
			Body: bodyOf(t, identcontracts.AccountRegistered{AccountID: accountID, Kind: "staff", RegisteredAt: secondAt})},
	} {
		if err := p.Process(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	got := e.knownRows(t)
	if len(got) != 1 || got[0].id != accountID || got[0].kind != "staff" || !got[0].at.Equal(secondAt) {
		t.Errorf("known_account = %+v, muốn một dòng %s staff lúc %v", got, accountID, secondAt)
	}
	if audits := e.auditRows(t); len(audits) != 2 {
		t.Errorf("audit_log có %d dòng, muốn 2 (mỗi message một dòng)", len(audits))
	}
}

// TestAccountRegisteredBodyHong kiểm body không phải JSON, thiếu accountId, kind sai, registeredAt hỏng và thiếu registeredAt đều trả ErrMalformed và không ghi gì.
func TestAccountRegisteredBodyHong(t *testing.T) {
	e := setup(t)
	p := e.processor()
	ctx := context.Background()
	accountID := uuid.NewV7()
	at := "2026-12-28T09:00:00Z"
	cases := []struct {
		name string
		body string
	}{
		{"không phải JSON", `không-phải-json`},
		{"thiếu accountId", `{"kind":"staff","registeredAt":"` + at + `"}`},
		{"thiếu kind", `{"accountId":"` + accountID.String() + `","registeredAt":"` + at + `"}`},
		{"kind sai", `{"accountId":"` + accountID.String() + `","kind":"admin","registeredAt":"` + at + `"}`},
		{"registeredAt hỏng", `{"accountId":"` + accountID.String() + `","kind":"staff","registeredAt":"không-phải-thời-gian"}`},
		{"accountId không phải uuid", `{"accountId":"không-phải-uuid","kind":"staff","registeredAt":"` + at + `"}`},
		{"thiếu registeredAt", `{"accountId":"` + accountID.String() + `","kind":"staff"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := inbox.Message{ID: uuid.NewV7(), Event: testEvent, Traceparent: testTraceparent, Body: []byte(c.body)}
			err := p.Process(ctx, m)
			if !errors.Is(err, inbox.ErrDeadLetter) || !errors.Is(err, inbox.ErrMalformed) {
				t.Errorf("Process = %v, muốn ErrDeadLetter bọc ErrMalformed", err)
			}
			known, inboxN, audits := e.counts(t)
			if known != 0 || inboxN != 0 || audits != 0 {
				t.Errorf("known_account/inbox/audit_log = %d/%d/%d, muốn đều 0", known, inboxN, audits)
			}
		})
	}
}
