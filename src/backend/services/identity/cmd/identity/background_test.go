package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"minibox/internal/testwait"
	"minibox/pkg/idempotency"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
)

// testWait chặn trên cho mọi lần chờ ngoài synctest, để test hỏng thay vì treo.
const testWait = 30 * time.Second

// fakePublisher gọi hàm tương ứng; hàm nil thì thành công ngay.
type fakePublisher struct {
	publish func(context.Context, outbox.Message) error
	declare func(context.Context) error
}

func (p fakePublisher) Publish(ctx context.Context, m outbox.Message) error {
	if p.publish == nil {
		return nil
	}
	return p.publish(ctx, m)
}

func (p fakePublisher) Declare(ctx context.Context) error {
	if p.declare == nil {
		return nil
	}
	return p.declare(ctx)
}

func start(ctx context.Context, pool *pgxpool.Pool, pub publisher) (wait func()) {
	tx := uow.New(pool)
	return startBackground(ctx, tx, pub, idempotency.New(tx))
}

// insertEvent thêm một sự kiện đã tới hạn; sentAge khác 0 là đã gửi cách đây chừng đó.
func insertEvent(t *testing.T, pool *pgxpool.Pool, sentAge time.Duration) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	if _, err := pool.Exec(context.Background(), `INSERT INTO outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES ($1, 'identity.AccountRegistered.v1', '{"name":"Ánh"}',
		        '00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01', 0, now(),
		        CASE WHEN $2::interval > '0' THEN now() - $2::interval END, now(), now())`, id, sentAge); err != nil {
		t.Fatal(err)
	}
	return id
}

// insertKey thêm một khóa chống trùng đã tạo cách đây age.
func insertKey(t *testing.T, pool *pgxpool.Pool, account uuid.UUID, age time.Duration) uuid.UUID {
	t.Helper()
	key := uuid.NewV7()
	if _, err := pool.Exec(context.Background(), `INSERT INTO idempotency_key
		(id, account_id, request_key, request_hash, created_at, updated_at)
		VALUES ($1, $2, $3, '\x01', now() - $4::interval, now() - $4::interval)`,
		uuid.NewV7(), account, key, age); err != nil {
		t.Fatal(err)
	}
	return key
}

func insertAccount(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	if _, err := pool.Exec(context.Background(), `INSERT INTO account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES ($1, 'staff', 'duc@x.vn', 'duc@x.vn', 'Đức', 'active', now(), now())`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// queryIDs đọc một cột uuid.
func queryIDs(t *testing.T, pool *pgxpool.Pool, sql string) []uuid.UUID {
	t.Helper()
	rows, err := pool.Query(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

const (
	allKeys   = `SELECT request_key FROM idempotency_key ORDER BY created_at`
	allEvents = `SELECT id FROM outbox ORDER BY id`
)

// logBuffer là nơi ghi log đọc được trong lúc service còn chạy.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureLogs(t *testing.T) *logBuffer {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	logs := &logBuffer{}
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	return logs
}

// TestBackgroundSendsAndPurges kiểm sự kiện có sẵn được gửi, dữ liệu quá hạn bị
// dọn lúc khởi động rồi mỗi giờ. Pool nằm trong synctest nên giờ chỉ trôi khi
// không còn truy vấn nào đang chạy.
func TestBackgroundSendsAndPurges(t *testing.T) {
	newDB(t)
	synctest.Test(t, func(t *testing.T) {
		pool := openPool(t)
		duc := insertAccount(t, pool)
		insertKey(t, pool, duc, 25*time.Hour)
		freshKey := insertKey(t, pool, duc, 23*time.Hour)
		insertEvent(t, pool, 8*24*time.Hour)
		recent := insertEvent(t, pool, 6*24*time.Hour)
		first, second := insertEvent(t, pool, 0), insertEvent(t, pool, 0)

		var sent []uuid.UUID
		ctx, cancel := context.WithCancel(t.Context())
		wait := start(ctx, pool, fakePublisher{publish: func(_ context.Context, m outbox.Message) error {
			sent = append(sent, m.ID)
			return nil
		}})
		defer wait()
		defer cancel()
		synctest.Wait()

		if want := []uuid.UUID{first, second}; !slices.Equal(sent, want) {
			t.Errorf("đã gửi %v, muốn %v", sent, want)
		}
		if got := queryIDs(t, pool, allKeys); !slices.Equal(got, []uuid.UUID{freshKey}) {
			t.Errorf("khóa còn lại %v, muốn chỉ khóa 23 giờ %v", got, freshKey)
		}
		if got, want := queryIDs(t, pool, allEvents), []uuid.UUID{recent, first, second}; !slices.Equal(got, want) {
			t.Errorf("sự kiện còn lại %v, muốn %v", got, want)
		}

		expired := insertKey(t, pool, duc, 25*time.Hour)
		synctest.Sleep(time.Hour - time.Second)
		if got, want := queryIDs(t, pool, allKeys), []uuid.UUID{expired, freshKey}; !slices.Equal(got, want) {
			t.Errorf("trước 1 giờ: khóa %v, muốn chưa dọn %v", got, want)
		}
		synctest.Sleep(time.Second)
		if got := queryIDs(t, pool, allKeys); !slices.Equal(got, []uuid.UUID{freshKey}) {
			t.Errorf("sau 1 giờ: khóa %v, muốn chỉ còn %v", got, freshKey)
		}
	})
}

// TestBackgroundRetriesDeclare kiểm Declare lỗi được log Warn và thử lại với
// khoảng nghỉ lùi dần tới 30 giây, trong khi relay vẫn gửi.
func TestBackgroundRetriesDeclare(t *testing.T) {
	newDB(t)
	synctest.Test(t, func(t *testing.T) {
		logs := captureLogs(t)
		pool := openPool(t)
		event := insertEvent(t, pool, 0)
		began := time.Now()
		var calls []time.Duration
		var sent []uuid.UUID
		ctx, cancel := context.WithCancel(t.Context())
		wait := start(ctx, pool, fakePublisher{
			publish: func(_ context.Context, m outbox.Message) error {
				sent = append(sent, m.ID)
				return nil
			},
			declare: func(context.Context) error {
				calls = append(calls, time.Since(began))
				if len(calls) < 8 {
					return errors.New("sai kiểu exchange")
				}
				return nil
			},
		})
		defer wait()
		defer cancel()
		synctest.Wait()
		if !slices.Equal(sent, []uuid.UUID{event}) {
			t.Errorf("Declare lỗi: đã gửi %v, muốn %v", sent, event)
		}

		synctest.Sleep(5 * time.Minute)
		var want []time.Duration
		for _, s := range []int{0, 1, 3, 7, 15, 31, 61, 91} {
			want = append(want, time.Duration(s)*time.Second)
		}
		if !slices.Equal(calls, want) {
			t.Errorf("Declare được gọi lúc %v, muốn %v rồi thôi", calls, want)
		}
		warns := 0
		for line := range strings.Lines(logs.String()) {
			var entry struct{ Level, Msg, Err string }
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Level == "WARN" && entry.Msg == "khai exchange lỗi" && entry.Err == "sai kiểu exchange" {
				warns++
			}
		}
		if warns != 7 {
			t.Errorf("có %d dòng Warn, muốn 7: %s", warns, logs)
		}
	})
}

// TestDeclareStops kiểm các đường dừng của declareEvents.
func TestDeclareStops(t *testing.T) {
	untilDone := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	t.Run("mỗi lần khai có hạn 5 giây", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			captureLogs(t)
			began := time.Now()
			var took time.Duration
			declareEvents(t.Context(), fakePublisher{declare: func(ctx context.Context) error {
				if took != 0 {
					return nil
				}
				select {
				case <-ctx.Done():
				case <-time.After(time.Minute):
				}
				took = time.Since(began)
				return errors.New("broker im lặng")
			}})
			if took != 5*time.Second {
				t.Errorf("Declare bị ngắt sau %s, muốn 5s", took)
			}
		})
	})
	t.Run("hủy khi đang khai thì không cảnh báo", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			logs := captureLogs(t)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			declareEvents(ctx, fakePublisher{declare: untilDone})
			if logs.String() != "" {
				t.Errorf("log = %s, muốn rỗng", logs)
			}
		})
	})
	t.Run("hủy khi đang nghỉ thì dừng ngay", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			captureLogs(t)
			ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
			defer cancel()
			began, calls := time.Now(), 0
			declareEvents(ctx, fakePublisher{declare: func(context.Context) error {
				calls++
				return errors.New("lỗi")
			}})
			if took := time.Since(began); took != 1500*time.Millisecond || calls != 2 {
				t.Errorf("dừng sau %s với %d lần khai, muốn 1.5s và 2 lần", took, calls)
			}
		})
	})
}

// queryHook gọi fn trước mỗi câu SQL.
type queryHook func(sql string)

func (h queryHook) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	h(q.SQL)
	return ctx
}

func (queryHook) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestBackgroundWaitsForEveryJob kiểm hủy ctx thì wait trả về, nhưng chỉ sau khi
// việc nền đang dở đã dừng.
func TestBackgroundWaitsForEveryJob(t *testing.T) {
	newDB(t)
	for _, busy := range []string{"relay", "declare", "purge"} {
		t.Run(busy, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				captureLogs(t)
				entered, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				hold := func(job string) {
					if job == busy {
						once.Do(func() {
							close(entered)
							<-release
						})
					}
				}
				cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
				if err != nil {
					t.Fatal(err)
				}
				cfg.ConnConfig.Tracer = queryHook(func(sql string) {
					if strings.HasPrefix(sql, "DELETE FROM idempotency_key") {
						hold("purge")
					}
				})
				pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
				insertEvent(t, pool, 0)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				wait := start(ctx, pool, fakePublisher{
					publish: func(context.Context, outbox.Message) error { hold("relay"); return nil },
					declare: func(context.Context) error { hold("declare"); return nil },
				})
				<-entered
				cancel()
				stopped := make(chan struct{})
				go func() {
					wait()
					close(stopped)
				}()
				synctest.Wait()
				select {
				case <-stopped:
					t.Errorf("wait trả về khi %s còn chạy", busy)
				default:
				}
				close(release)
				<-stopped // treo thì synctest báo deadlock
			})
		})
	}
}

// useFreePort trỏ server sang một cổng trống và trả địa chỉ của nó.
func useFreePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	prev := listenAddr
	t.Cleanup(func() { listenAddr = prev })
	listenAddr = l.Addr().String()
	return listenAddr
}

func accepts(addr string) bool {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// receive chờ một giá trị từ ch; hết giờ thì test hỏng.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testWait):
		t.Fatalf("hết %s mà chưa thấy: %s", testWait, what)
		panic("không tới đây")
	}
}

// TestServeStopsBackgroundAfterRequests kiểm lúc dừng: relay còn gửi khi request
// cuối chưa xong, và serve chỉ trả về khi relay đã trả kết nối về pool.
func TestServeStopsBackgroundAfterRequests(t *testing.T) {
	newDB(t)
	captureLogs(t)
	addr, pool := useFreePort(t), openPool(t)
	tx := uow.New(pool)

	publishing := make(chan uuid.UUID, 1)
	pub := fakePublisher{publish: func(ctx context.Context, m outbox.Message) error {
		publishing <- m.ID
		<-ctx.Done()
		return ctx.Err()
	}}
	inFlight, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inFlight)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		err  error
		busy int32
	}
	served := make(chan result, 1)
	go func() {
		err := serve(ctx, h, tx, pub, idempotency.New(tx))
		served <- result{err, pool.Stat().AcquiredConns()}
	}()
	t.Cleanup(cancel)
	t.Cleanup(releaseOnce)
	testwait.Until(t, testWait, "server nhận kết nối", func() bool { return accepts(addr) })

	status := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err != nil {
			status <- err.Error()
			return
		}
		resp.Body.Close()
		status <- resp.Status
	}()
	receive(t, inFlight, "request đang chạy")
	cancel()
	testwait.Until(t, testWait, "server thôi nhận kết nối", func() bool { return !accepts(addr) })

	event := insertEvent(t, pool, 0)
	if got := receive(t, publishing, "relay gửi sự kiện khi request cuối chưa xong"); got != event {
		t.Errorf("relay gửi %v, muốn %v", got, event)
	}
	releaseOnce()
	if got := receive(t, status, "phản hồi của request cuối"); got != "204 No Content" {
		t.Errorf("request cuối nhận %q, muốn 204", got)
	}
	got := receive(t, served, "serve trả về")
	if got.err != nil || got.busy != 0 {
		t.Errorf("serve trả %v với %d kết nối còn giữ, muốn nil và 0", got.err, got.busy)
	}
}

// TestServerWorksWithoutBroker chạy server thật khi RabbitMQ ngừng: vẫn sẵn sàng,
// tạo nhân viên vẫn thành công, sự kiện nằm chờ, việc dọn vẫn chạy, và log không
// lộ mật khẩu broker.
func TestServerWorksWithoutBroker(t *testing.T) {
	newDB(t)
	pool := openPool(t)
	insertKey(t, pool, insertAccount(t, pool), 25*time.Hour)
	signer, keyPEM := newSigner(t)
	brokerAddr := useFreePort(t) // không ai lắng nghe ở đây
	addr := useFreePort(t)
	t.Setenv("JWT_ISSUER", testIssuer)
	t.Setenv("JWT_SIGNING_KEY", string(keyPEM))
	t.Setenv("MFA_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("RABBITMQ_URL", fmt.Sprintf("amqp://identity:mat-khau-broker@%s/", brokerAddr))

	logs := captureLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	code := make(chan int, 1)
	go func() { code <- run(ctx, nil, logs, logs) }()
	t.Cleanup(cancel)
	testwait.Until(t, testWait, "server nhận kết nối", func() bool { return accepts(addr) })

	r := newStaffRequest(t, pool, signer)
	r.RequestURI = "" // request của httptest dùng cho server; client không nhận trường này
	r.URL.Scheme, r.URL.Host = "http", addr
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("tạo nhân viên khi broker ngừng: %s, muốn 201", resp.Status)
	}
	testwait.Until(t, testWait, "relay và Declare báo lỗi broker", func() bool {
		s := logs.String()
		return strings.Contains(s, "outbox: gửi lô sự kiện lỗi") && strings.Contains(s, "khai exchange lỗi")
	})
	ready, err := http.Get("http://" + addr + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK {
		t.Errorf("/health/ready = %s, muốn 200", ready.Status)
	}
	// Khóa của request vừa rồi còn; khóa 25 giờ bị dọn.
	testwait.Until(t, testWait, "khóa quá hạn bị dọn", func() bool { return len(queryIDs(t, pool, allKeys)) == 1 })

	cancel()
	if got := receive(t, code, "server thoát"); got != 0 {
		t.Errorf("mã thoát = %d, muốn 0: %s", got, logs)
	}
	if rows := queryIDs(t, pool, `SELECT id FROM outbox WHERE sent_at IS NULL AND attempt_count = 0`); len(rows) != 1 {
		t.Errorf("sự kiện nằm chờ = %v, muốn đúng 1", rows)
	}
	if strings.Contains(logs.String(), "mat-khau-broker") {
		t.Errorf("log lộ mật khẩu broker: %s", logs)
	}
}
