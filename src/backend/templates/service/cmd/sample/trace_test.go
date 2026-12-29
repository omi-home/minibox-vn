// Khi chép mẫu: thay tên biến môi trường, sự kiện và bảng kỳ vọng bằng của service mới; giữ cấu trúc test đen hộp qua broker thật.

//go:build rabbitmq

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"uuid"

	"minibox/internal/testwait"
	"minibox/pkg/audit"
	"minibox/pkg/httpx"
	"minibox/pkg/inbox"
	"minibox/pkg/outbox"
	"minibox/pkg/rabbitmq"
	"minibox/pkg/uow"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/contracts"
	"minibox/templates/service/internal/app"
)

const (
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testTraceparent = "00-" + testTraceID + "-00f067aa0ba902b7-01"
)

// traceTestContext trả ctx có hạn chờ testWait; hủy khi test xong.
func traceTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

// brokerURL trả địa chỉ RabbitMQ của test; thiếu thì báo lỗi ngay.
func brokerURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_RABBITMQ_URL")
	if url == "" {
		t.Fatal("thiếu TEST_RABBITMQ_URL")
	}
	return url
}

// declareEvent khai exchange của event bằng Publisher thật rồi gắn vào đó một
// queue mới, để message gửi trước khi consumer chạy vẫn nằm chờ. Queue và
// dead-letter của nó bị xóa khi test xong.
func declareEvent(t *testing.T, url, event string) (*rabbitmq.Publisher, rabbitmq.Queue) {
	t.Helper()
	conn, err := amqp.Dial(url)
	if err != nil {
		t.Fatalf("nối RabbitMQ của test: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	q := rabbitmq.Queue{Name: "trace-test." + rand.Text(), Events: []string{event}}
	// Không xóa exchange của event: nó mang tên sự kiện thật, và broker của test có thể đang phục vụ service khác.
	t.Cleanup(func() {
		_, queueErr := ch.QueueDelete(q.Name, false, false, false)
		_, deadErr := ch.QueueDelete(q.Name+".dead-letter", false, false, false)
		if err := errors.Join(queueErr, deadErr,
			ch.ExchangeDelete(q.Name+".dead-letter", false, false)); err != nil {
			t.Errorf("xóa queue %s: %v", q.Name, err)
		}
	})

	pub := rabbitmq.NewPublisher(url, event)
	t.Cleanup(func() { _ = pub.Close() })
	if err := pub.Declare(traceTestContext(t)); err != nil {
		t.Fatal(err)
	}
	// Cùng thuộc tính với rabbitmq.Consume, nếu khác thì broker từ chối khai lại.
	if _, err := ch.QueueDeclare(q.Name, true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := ch.QueueBind(q.Name, "", event, false, nil); err != nil {
		t.Fatal(err)
	}
	return pub, q
}

// startConsume chạy rabbitmq.Consume với p; dừng khi test xong.
func startConsume(t *testing.T, url string, q rabbitmq.Queue, p *inbox.Processor) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rabbitmq.Consume(ctx, url, q, p.Process)
	}()
	t.Cleanup(func() {
		cancel()
		receive(t, done, "Consume dừng khi ctx hủy")
	})
}

// auditTraces đọc trace_id của mọi dòng nhật ký có action trên target, theo thứ tự ghi.
func auditTraces(t *testing.T, pool *pgxpool.Pool, action string, target uuid.UUID) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT coalesce(trace_id, '') FROM audit_log WHERE action = $1 AND target_id = $2 ORDER BY created_at`, action, target)
	if err != nil {
		t.Fatal(err)
	}
	traces, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return traces
}

// requestLogTraces đọc trace_id của mọi dòng log "request".
func requestLogTraces(t *testing.T, logs string) []string {
	t.Helper()
	var traces []string
	for line := range strings.Lines(logs) {
		var entry struct {
			Msg     string `json:"msg"`
			TraceID string `json:"trace_id"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("dòng log không phải JSON: %q: %v", line, err)
		}
		if entry.Msg == "request" {
			traces = append(traces, entry.TraceID)
		}
	}
	return traces
}

// TestTraceReachesConsumer kiểm trace_id đi từ request tới consumer qua broker
// thật: POST /sample-items mang traceparent cho trước vào handler thật, relay
// và Publisher thật gửi sample.SampleItemCreated.v1, consumer thử nhận bằng
// rabbitmq.Consume và inbox.Processor thì httpx.TraceID trong handler,
// trace_id trong nhật ký và trong log của request đều bằng trace đã gửi.
func TestTraceReachesConsumer(t *testing.T) {
	const consumedAction = "sample_item_consumed"
	broker := brokerURL(t)
	newDB(t)
	pool := openPool(t)
	logs := captureLogs(t)
	key, issuerURL := startJWKS(t)

	req := httptest.NewRequest(http.MethodPost, "/sample-items", strings.NewReader(`{"name":"Hộp Ánh"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+signedToken(t, key, issuerURL))
	req.Header.Set("Idempotency-Key", uuid.New().String())
	req.Header.Set("traceparent", testTraceparent)
	rec := httptest.NewRecorder()
	newHandler(pool, issuerURL).ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /sample-items = %d %s, muốn 201", rec.Code, rec.Body)
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("đọc phản hồi tạo: %v", err)
	}
	want := []string{testTraceID}
	if got := auditTraces(t, pool, app.ActionSampleItemCreated, created.ID); !slices.Equal(got, want) {
		t.Errorf("trace_id trong nhật ký của request = %q, muốn %q", got, want)
	}
	if got := requestLogTraces(t, logs.String()); !slices.Equal(got, want) {
		t.Errorf("trace_id trong log của request = %q, muốn %q", got, want)
	}

	pub, q := declareEvent(t, broker, contracts.SampleItemCreatedV1)
	tx := uow.New(pool)
	if sent, err := outbox.NewRelay(tx, pub).SendBatch(traceTestContext(t)); err != nil || sent != 1 {
		t.Fatalf("SendBatch = %d, %v, muốn 1, nil", sent, err)
	}

	handled := make(chan string, 1)
	startConsume(t, broker, q, inbox.NewProcessor(tx, pool.Ping, map[string]inbox.Handler{
		contracts.SampleItemCreatedV1: func(ctx context.Context, _ inbox.Message) error {
			select {
			case handled <- httpx.TraceID(ctx):
			default: // lần giao lại; test chỉ đọc lần đầu
			}
			return audit.Writer{}.Write(ctx, audit.Entry{
				Action: consumedAction,
				Target: audit.Party{Kind: "sample_item", ID: created.ID, Name: "Hộp Ánh"},
			})
		},
	}))
	if got := receive(t, handled, "consumer nhận sample.SampleItemCreated.v1"); got != testTraceID {
		t.Errorf("httpx.TraceID trong handler = %q, muốn %q", got, testTraceID)
	}
	var consumed []string
	testwait.Until(t, testWait, "nhật ký của consumer", func() bool {
		consumed = auditTraces(t, pool, consumedAction, created.ID)
		return len(consumed) > 0
	})
	if !slices.Equal(consumed, want) {
		t.Errorf("trace_id trong nhật ký của consumer = %q, muốn %q", consumed, want)
	}
}

// TestTraceAccountRegisteredDeliveredTwice kiểm message
// identity.AccountRegistered.v1 gửi hai lần cùng message id, qua
// rabbitmq.Consume và processor của binary, chỉ được xử lý một lần.
func TestTraceAccountRegisteredDeliveredTwice(t *testing.T) {
	broker := brokerURL(t)
	newDB(t)
	pool := openPool(t)
	pub, q := declareEvent(t, broker, identcontracts.AccountRegisteredV1)
	startConsume(t, broker, q, newProcessor(uow.New(pool), pool))

	message := func(account uuid.UUID) outbox.Message {
		body, err := json.Marshal(identcontracts.AccountRegistered{
			AccountID: account, Kind: "staff", RegisteredAt: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		return outbox.Message{ID: uuid.NewV7(), Event: identcontracts.AccountRegisteredV1, Body: body, Traceparent: testTraceparent}
	}
	account, markerAccount := uuid.NewV7(), uuid.NewV7()
	twice, marker := message(account), message(markerAccount)
	for _, m := range []outbox.Message{twice, twice, marker} {
		if err := pub.Publish(traceTestContext(t), m); err != nil {
			t.Fatal(err)
		}
	}

	// Consume xử lý lần lượt, nên có dòng của marker thì cả hai lần giao trước đã xong.
	const allAccounts = `SELECT id FROM known_account ORDER BY id`
	testwait.Until(t, testWait, "known_account của message mốc", func() bool {
		return slices.Contains(queryIDs(t, pool, allAccounts), markerAccount)
	})
	if got, want := queryIDs(t, pool, allAccounts), []uuid.UUID{account, markerAccount}; !slices.Equal(got, want) {
		t.Errorf("known_account = %v, muốn %v", got, want)
	}
	if got, want := auditTraces(t, pool, app.ActionKnownAccountRemembered, account), []string{testTraceID}; !slices.Equal(got, want) {
		t.Errorf("trace_id trong nhật ký của tài khoản gửi hai lần = %q, muốn đúng một dòng %q", got, want)
	}
	if got, want := queryIDs(t, pool, allInbox), []uuid.UUID{twice.ID, marker.ID}; !slices.Equal(got, want) {
		t.Errorf("inbox = %v, muốn %v", got, want)
	}
}
