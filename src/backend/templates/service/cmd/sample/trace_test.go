// Khi chép mẫu: thay tên biến môi trường, sự kiện và bảng kỳ vọng bằng của service mới; giữ cấu trúc test đen hộp qua broker thật.

//go:build rabbitmq

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"crypto/ecdsa"
	"crypto/elliptic"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/httpx"
	"minibox/pkg/inbox"
	"minibox/pkg/migrate"
	"minibox/pkg/outbox"
	"minibox/pkg/rabbitmq"
	"minibox/pkg/uow"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/contracts"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/app"

	"uuid"
)

// traceTestContext trả ctx có hạn chờ testWait; hủy khi test xong.
func traceTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

// startJWKS chạy máy chủ JWKS giả trên cổng ngẫu nhiên và trả URL của nó.
func startJWKS(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	jwks, err := authn.MarshalJWKS(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(jwks)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// newTracePool dựng schema sample đã migrate qua pgtest và trả pool.
func newTracePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(traceTestContext(t), db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(traceTestContext(t), db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// cleanupQueue xóa queue và queue dead-letter trong t.Cleanup.
func cleanupQueue(t *testing.T, url, queue string) {
	t.Helper()
	t.Cleanup(func() {
		conn, err := amqp.Dial(url)
		if err != nil {
			t.Errorf("xóa queue %s: %v", queue, err)
			return
		}
		defer func() { _ = conn.Close() }()
		ch, err := conn.Channel()
		if err != nil {
			t.Errorf("xóa queue %s: %v", queue, err)
			return
		}
		defer func() { _ = ch.Close() }()
		if _, err := ch.QueueDelete(queue, false, false, false); err != nil {
			t.Errorf("xóa queue %s: %v", queue, err)
		}
		if _, err := ch.QueueDelete(queue+".dead-letter", false, false, false); err != nil {
			t.Errorf("xóa queue dead-letter %s: %v", queue, err)
		}
		if err := ch.ExchangeDelete(queue+".dead-letter", false, false); err != nil {
			t.Errorf("xóa exchange dead-letter %s: %v", queue, err)
		}
	})
}

// startConsume chạy rabbitmq.Consume với process cho trước; hủy ctx khi test xong.
func startConsume(t *testing.T, url string, q rabbitmq.Queue, process func(context.Context, inbox.Message) *inbox.Processor) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		rabbitmq.Consume(ctx, url, q, func(ctx context.Context, m inbox.Message) error {
			return process(ctx, m).Process(ctx, m)
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("Consume không dừng khi ctx hủy")
		}
	})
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

// TestTraceReachesConsumer kiểm trace_id đi từ request tới consumer qua broker
// thật: POST /sample-items mang traceparent cho trước vào handler thật, relay
// và Publisher thật gửi sample.SampleItemCreated.v1, consumer thử nhận bằng
// rabbitmq.Consume và inbox.Processor thì httpx.TraceID trong handler,
// trace_id trong nhật ký và trong log của request đều bằng trace đã gửi.
func TestTraceReachesConsumer(t *testing.T) {
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const traceparent = "00-" + traceID + "-00f067aa0ba902b7-01"

	broker := brokerURL(t)
	pool := newTracePool(t)
	logs := captureLogs(t)

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuerURL := startJWKS(t, key)
	handler := newHandler(pool, issuerURL)

	req, err := http.NewRequest(http.MethodPost, "/sample-items", strings.NewReader(`{"name":"Hộp Ánh"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+signedToken(t, key, issuerURL))
	req.Header.Set("Idempotency-Key", uuid.New().String())
	req.Header.Set("traceparent", traceparent)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /sample-items = %d %s, muốn 201", rec.Code, rec.Body)
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("đọc phản hồi tạo: %v", err)
	}

	// Nhật ký của request đã ghi cùng trace_id.
	var auditTrace string
	if err := pool.QueryRow(context.Background(),
		`SELECT coalesce(trace_id, '') FROM audit_log WHERE action = $1 AND target_id = $2`,
		app.ActionSampleItemCreated, created.ID).Scan(&auditTrace); err != nil {
		t.Fatal(err)
	}
	if auditTrace != traceID {
		t.Errorf("trace_id nhật ký tạo = %q, muốn %q", auditTrace, traceID)
	}

	// Log của request mang cùng trace_id.
	if logs := logs.String(); !strings.Contains(logs, `"trace_id":"`+traceID+`"`) || !strings.Contains(logs, `"msg":"request"`) {
		t.Errorf("log request thiếu trace_id %s: %s", traceID, logs)
	}

	// Relay và Publisher thật gửi sự kiện từ outbox.
	pub := rabbitmq.NewPublisher(broker, contracts.SampleItemCreatedV1)
	t.Cleanup(func() { _ = pub.Close() })
	if err := pub.Declare(traceTestContext(t)); err != nil {
		t.Fatal(err)
	}
	tx := uow.New(pool)
	if sent, err := outbox.NewRelay(tx, pub).SendBatch(traceTestContext(t)); err != nil || sent != 1 {
		t.Fatalf("SendBatch = %d, %v, muốn 1, nil", sent, err)
	}

	// Consumer thử nhận sự kiện bằng rabbitmq.Consume và inbox.Processor.
	queueName := "trace-test." + rand.Text()
	cleanupQueue(t, broker, queueName)
	traceCh := make(chan string, 8)
	processor := inbox.NewProcessor(tx, pool.Ping, map[string]inbox.Handler{
		contracts.SampleItemCreatedV1: func(ctx context.Context, m inbox.Message) error {
			traceCh <- httpx.TraceID(ctx)
			return audit.Writer{}.Write(ctx, audit.Entry{
				Action: app.ActionSampleItemCreated,
				Target: audit.Party{Kind: "sample_item", ID: created.ID, Name: "Hộp Ánh"},
			})
		},
	})
	startConsume(t, broker, rabbitmq.Queue{Name: queueName, Events: []string{contracts.SampleItemCreatedV1}},
		func(context.Context, inbox.Message) *inbox.Processor { return processor })

	select {
	case got := <-traceCh:
		if got != traceID {
			t.Errorf("httpx.TraceID trong handler = %q, muốn %q", got, traceID)
		}
	case <-time.After(testWait):
		t.Fatal("consumer không nhận được sự kiện sample.SampleItemCreated.v1")
	}

	// Nhật ký từ phía nhận mang cùng trace_id của message.
	testwait.Until(t, testWait, "nhật ký phía nhận mang trace của message", func() bool {
		var n int
		if err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM audit_log WHERE action = $1 AND target_id = $2 AND coalesce(trace_id, '') = $3`,
			app.ActionSampleItemCreated, created.ID, traceID).Scan(&n); err != nil {
			return false
		}
		return n >= 2
	})
}

// TestTraceAccountRegisteredDeliveredTwice kiểm message
// identity.AccountRegistered.v1 gửi hai lần cùng message id tới queue của mẫu
// qua rabbitmq.Consume và inbox.Processor thật chỉ ghi một dòng known_account.
func TestTraceAccountRegisteredDeliveredTwice(t *testing.T) {
	broker := brokerURL(t)
	pool := newTracePool(t)
	tx := uow.New(pool)

	// Exchange cần có trước khi consumer gắn queue, như phía gửi của identity.
	idPub := rabbitmq.NewPublisher(broker, identcontracts.AccountRegisteredV1)
	t.Cleanup(func() { _ = idPub.Close() })
	if err := idPub.Declare(traceTestContext(t)); err != nil {
		t.Fatal(err)
	}

	queueName := "trace-test." + rand.Text()
	cleanupQueue(t, broker, queueName)
	startConsume(t, broker, rabbitmq.Queue{Name: queueName, Events: []string{identcontracts.AccountRegisteredV1}},
		func(context.Context, inbox.Message) *inbox.Processor { return newProcessor(tx, pool) })

	accountID := uuid.NewV7()
	messageID := uuid.NewV7()
	registeredAt := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	body, err := json.Marshal(identcontracts.AccountRegistered{
		AccountID: accountID, Kind: "staff", RegisteredAt: registeredAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := idPub.Publish(traceTestContext(t), outbox.Message{
			ID: messageID, Event: identcontracts.AccountRegisteredV1, Body: body,
			Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		}); err != nil {
			t.Fatal(err)
		}
	}

	testwait.Until(t, testWait, "known_account được ghi một lần từ message gửi hai lần", func() bool {
		var n int
		err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM known_account WHERE id = $1`, accountID).Scan(&n)
		return err == nil && n == 1
	})
	var knownCount, auditCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM known_account WHERE id = $1`, accountID).Scan(&knownCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE action = $1 AND target_id = $2`,
		app.ActionKnownAccountRemembered, accountID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if knownCount != 1 || auditCount != 1 {
		t.Errorf("known_account = %d dòng, audit_log = %d dòng, muốn 1/1 sau hai lần gửi cùng message id", knownCount, auditCount)
	}
}
