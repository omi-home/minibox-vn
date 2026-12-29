package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"

	"uuid"
)

const (
	// testWait chặn trên cho mọi lần chờ, để test hỏng thay vì treo.
	testWait = 30 * time.Second

	relayTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	relayTraceparent = "00-" + relayTraceID + "-00f067aa0ba902b7-01"
	relayEvent       = "identity.AccountRegistered.v1"
)

// Ba id theo đúng thứ tự gửi.
var (
	firstID  = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	secondID = uuid.MustParse("01900000-0000-7000-8000-000000000002")
	thirdID  = uuid.MustParse("01900000-0000-7000-8000-000000000003")
)

// relayEnv là bảng outbox thật của identity, đã migrate.
type relayEnv struct {
	db   *pgtest.DB
	pool *pgxpool.Pool
}

func newRelayEnv(t *testing.T) *relayEnv {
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
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &relayEnv{db: db, pool: pool}
}

// alter chạy một câu DDL bằng role chủ bảng.
func (e *relayEnv) alter(t *testing.T, sql string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, e.db.MigratorURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// insert thêm một dòng chưa gửi, đến hạn sau due (âm là đã tới hạn).
func (e *relayEnv) insert(t *testing.T, id uuid.UUID, name string, attempts int, due time.Duration) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, created_at, updated_at)
		VALUES ($1, $2, jsonb_build_object('name', $3::text), $4, $5, now() + $6::interval,
		        now() - interval '1 hour', now() - interval '1 hour')`,
		id, relayEvent, name, relayTraceparent, attempts, due); err != nil {
		t.Fatal(err)
	}
}

// outboxState là các cột relay được phép đổi.
type outboxState struct {
	Attempts               int
	Next, Updated, Created time.Time
	Sent                   *time.Time
}

func (e *relayEnv) state(t *testing.T, id uuid.UUID) outboxState {
	t.Helper()
	var s outboxState
	if err := e.pool.QueryRow(context.Background(), `SELECT attempt_count, next_attempt_at, updated_at, created_at, sent_at
		FROM outbox WHERE id = $1`, id).Scan(&s.Attempts, &s.Next, &s.Updated, &s.Created, &s.Sent); err != nil {
		t.Fatal(err)
	}
	return s
}

// dbClock trả clock_timestamp() của PostgreSQL: cùng đồng hồ với các mốc do
// database tính (next_attempt_at, sent_at, updated_at), không lệch với đồng
// hồ của máy chạy test.
func (e *relayEnv) dbClock(t *testing.T) time.Time {
	t.Helper()
	var now time.Time
	if err := e.pool.QueryRow(testContext(t), `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatalf("đọc clock_timestamp(): %v", err)
	}
	return now
}

// wantUnchanged kiểm dòng id còn y nguyên như before.
func (e *relayEnv) wantUnchanged(t *testing.T, id uuid.UUID, before outboxState) {
	t.Helper()
	if got := e.state(t, id); !reflect.DeepEqual(got, before) {
		t.Errorf("dòng %v = %+v, muốn giữ nguyên %+v", id, got, before)
	}
}

// wantSent kiểm dòng id đã đánh dấu gửi và không bị tính lần lỗi.
func (e *relayEnv) wantSent(t *testing.T, id uuid.UUID) {
	t.Helper()
	s := e.state(t, id)
	if s.Sent == nil || s.Attempts != 0 || !s.Updated.After(s.Created) {
		t.Errorf("dòng %v = %+v, muốn có sent_at, attempt_count 0 và updated_at mới", id, s)
	}
}

// fakePublisher ghi lại mọi message rồi trả kết quả của reply (nil là xác nhận).
type fakePublisher struct {
	got   []Message
	reply func(ctx context.Context, m Message) error
}

func (p *fakePublisher) Publish(ctx context.Context, m Message) error {
	p.got = append(p.got, m)
	if p.reply == nil {
		return nil
	}
	return p.reply(ctx, m)
}

// wantIDs so đúng thứ tự id các message đã nhận.
func (p *fakePublisher) wantIDs(t *testing.T, want ...uuid.UUID) {
	t.Helper()
	var got []uuid.UUID
	for _, m := range p.got {
		got = append(got, m.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("đã gửi %v, muốn %v", got, want)
	}
}

// failFor trả err cho message id, xác nhận các message khác.
func failFor(id uuid.UUID, err error) func(context.Context, Message) error {
	return func(_ context.Context, m Message) error {
		if m.ID == id {
			return err
		}
		return nil
	}
}

func (e *relayEnv) relay(pub Publisher) *Relay { return NewRelay(uow.New(e.pool), pub) }

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

func wantBatch(t *testing.T, r *Relay, want int) {
	t.Helper()
	if sent, err := r.SendBatch(testContext(t)); err != nil || sent != want {
		t.Fatalf("SendBatch = %d, %v, muốn %d, nil", sent, err, want)
	}
}

// captureLogs chuyển slog mặc định sang buffer cho tới khi test xong.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// wantLog kiểm log có đúng một dòng mức level, trả dòng đó.
func wantLog(t *testing.T, buf *bytes.Buffer, level string) map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(buf.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log %q: %v", line, err)
		}
		if m["level"] == level {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		t.Fatalf("có %d dòng log %s, muốn 1: %s", len(found), level, buf)
	}
	return found[0]
}

// wantEventFields kiểm log nhận dạng đúng sự kiện và không lộ body.
func wantEventFields(t *testing.T, buf *bytes.Buffer, line map[string]any, id uuid.UUID) {
	t.Helper()
	for key, want := range map[string]string{"message_id": id.String(), "event": relayEvent, "trace_id": relayTraceID} {
		if line[key] != want {
			t.Errorf("log %s = %v, muốn %s", key, line[key], want)
		}
	}
	if strings.Contains(buf.String(), "Ánh") || strings.Contains(buf.String(), "Đức") {
		t.Errorf("log chứa body: %s", buf)
	}
}

// wantOnlySentLog kiểm log chỉ có một dòng: INFO của sự kiện id đã gửi.
func wantOnlySentLog(t *testing.T, buf *bytes.Buffer, id uuid.UUID) {
	t.Helper()
	wantEventFields(t, buf, wantLog(t, buf, "INFO"), id)
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Errorf("có %d dòng log, muốn chỉ dòng của sự kiện đã gửi: %s", n, buf)
	}
}

func TestSendBatchSendsInIDOrderOnce(t *testing.T) {
	e := newRelayEnv(t)
	// Dòng id lớn hơn được chèn trước và đến hạn sớm hơn: chỉ id quyết định thứ tự.
	e.insert(t, secondID, "Đức", 0, -time.Hour)
	e.insert(t, firstID, "Ánh", 0, -time.Minute)
	pub := &fakePublisher{}
	r := e.relay(pub)
	wantBatch(t, r, 2)

	want := []Message{
		{ID: firstID, Event: relayEvent, Body: []byte(`{"name": "Ánh"}`), Traceparent: relayTraceparent},
		{ID: secondID, Event: relayEvent, Body: []byte(`{"name": "Đức"}`), Traceparent: relayTraceparent},
	}
	if !reflect.DeepEqual(pub.got, want) {
		t.Fatalf("đã gửi %s, muốn %s", pub.got, want)
	}
	e.wantSent(t, firstID)
	e.wantSent(t, secondID)

	wantBatch(t, r, 0)
	pub.wantIDs(t, firstID, secondID)
}

func TestSendBatchSkipsEventNotDue(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 3, time.Hour)
	e.insert(t, secondID, "Đức", 0, -time.Second)
	before := e.state(t, firstID)
	pub := &fakePublisher{}
	wantBatch(t, e.relay(pub), 1)
	pub.wantIDs(t, secondID)
	e.wantUnchanged(t, firstID, before)
}

func TestSendBatchStopsAtFifty(t *testing.T) {
	e := newRelayEnv(t)
	var ids []uuid.UUID
	for i := range 51 {
		id := uuid.MustParse(fmt.Sprintf("01900000-0000-7000-8000-%012d", i))
		ids = append(ids, id)
		e.insert(t, id, "Ánh", 0, -time.Second)
	}
	pub := &fakePublisher{}
	r := e.relay(pub)
	wantBatch(t, r, 50)
	pub.wantIDs(t, ids[:50]...)
	wantBatch(t, r, 1)
	pub.wantIDs(t, ids...)
}

func TestSendBatchPostponesRejectedEvent(t *testing.T) {
	for _, c := range []struct {
		attempts int
		delay    time.Duration
	}{
		{0, time.Second},
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{8, 256 * time.Second},
		{9, 5 * time.Minute},
		{5000, 5 * time.Minute},
	} {
		t.Run(fmt.Sprintf("đã lỗi %d lần", c.attempts), func(t *testing.T) {
			e := newRelayEnv(t)
			e.insert(t, firstID, "Ánh", c.attempts, -time.Second)
			e.insert(t, secondID, "Đức", 0, -time.Second)
			var rejectedAt time.Time
			pub := &fakePublisher{reply: func(_ context.Context, m Message) error {
				if m.ID != firstID {
					return nil
				}
				rejectedAt = e.dbClock(t)
				return errors.New("broker từ chối")
			}}
			wantBatch(t, e.relay(pub), 1)
			after := e.dbClock(t)

			pub.wantIDs(t, firstID, secondID)
			e.wantSent(t, secondID)
			s := e.state(t, firstID)
			if s.Attempts != c.attempts+1 || s.Sent != nil || !s.Updated.After(s.Created) {
				t.Errorf("dòng bị từ chối = %+v, muốn attempt_count %d, chưa gửi, updated_at mới", s, c.attempts+1)
			}
			// Khoảng chờ tính từ lúc bị từ chối, không phải từ lúc mở transaction.
			if s.Next.Before(rejectedAt.Add(c.delay)) || s.Next.After(after.Add(c.delay)) {
				t.Errorf("next_attempt_at = %v, muốn %v sau %v", s.Next, c.delay, rejectedAt)
			}
		})
	}
}

func TestSendBatchTriesEventOncePerBatch(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 0, -time.Second)
	pub := &fakePublisher{reply: func(ctx context.Context, m Message) error {
		if m.ID == firstID {
			return errors.New("broker từ chối")
		}
		// Lô kéo dài tới khi sự kiện một lại đến hạn.
		_, err := e.pool.Exec(ctx, `UPDATE outbox SET next_attempt_at = now() - interval '1 second' WHERE id = $1`, firstID)
		return err
	}}
	r := e.relay(pub)
	wantBatch(t, r, 1)
	pub.wantIDs(t, firstID, secondID)
	// Lô sau mới thử lại.
	wantBatch(t, r, 0)
	pub.wantIDs(t, firstID, secondID, firstID)
}

func TestSendBatchStopsWhenBrokerUnavailable(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 2, -time.Second)
	e.insert(t, thirdID, "Bình", 0, -time.Second)
	second, third := e.state(t, secondID), e.state(t, thirdID)
	logs := captureLogs(t)
	pub := &fakePublisher{reply: failFor(secondID, fmt.Errorf("nối broker: %w", ErrUnavailable))}

	sent, err := e.relay(pub).SendBatch(testContext(t))
	if sent != 1 || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("SendBatch = %d, %v, muốn 1, ErrUnavailable", sent, err)
	}
	pub.wantIDs(t, firstID, secondID)
	e.wantSent(t, firstID)
	e.wantUnchanged(t, secondID, second)
	e.wantUnchanged(t, thirdID, third)
	wantOnlySentLog(t, logs, firstID)
}

func TestSendBatchCancelledKeepsEventUntouched(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 2, -time.Second)
	second := e.state(t, secondID)
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	logs := captureLogs(t)
	pub := &fakePublisher{reply: func(ctx context.Context, m Message) error {
		if m.ID == firstID {
			return nil
		}
		cancel()
		<-ctx.Done()
		return errors.New("kênh đã đóng")
	}}

	sent, err := e.relay(pub).SendBatch(ctx)
	if sent != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("SendBatch = %d, %v, muốn 1, context.Canceled", sent, err)
	}
	// Dừng vì ctx hủy, không phải vì câu ghi lần lỗi hỏng theo.
	if strings.Contains(err.Error(), "outbox: lùi lần gửi") {
		t.Errorf("err = %v, muốn không thử ghi lần lỗi", err)
	}
	e.wantSent(t, firstID)
	e.wantUnchanged(t, secondID, second)
	wantOnlySentLog(t, logs, firstID)
}

func TestSendBatchLimitsEachPublish(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 0, -time.Second)
	pub := &fakePublisher{reply: func(ctx context.Context, m Message) error {
		deadline, ok := ctx.Deadline()
		if left := time.Until(deadline); !ok || left > 5*time.Second || left < 3*time.Second {
			t.Errorf("Publish %v còn %v (có hạn: %v), muốn hạn 5 giây riêng", m.ID, left, ok)
		}
		return nil
	}}
	wantBatch(t, e.relay(pub), 2)
}

func TestSendBatchConcurrentRelaysDoNotShareEvent(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 0, -time.Second)
	ctx := testContext(t)
	holding, release := make(chan struct{}), make(chan struct{})
	slow := &fakePublisher{reply: func(ctx context.Context, _ Message) error {
		close(holding)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	type result struct {
		sent int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		sent, err := e.relay(slow).SendBatch(ctx)
		done <- result{sent, err}
	}()
	select {
	case <-holding:
	case <-ctx.Done():
		t.Fatal("relay thứ nhất không giữ dòng nào")
	}

	fast := &fakePublisher{}
	wantBatch(t, e.relay(fast), 1)
	fast.wantIDs(t, secondID)

	close(release)
	if got := <-done; got.err != nil || got.sent != 1 {
		t.Fatalf("relay thứ nhất = %d, %v, muốn 1, nil", got.sent, got.err)
	}
	slow.wantIDs(t, firstID)
	e.wantSent(t, firstID)
	e.wantSent(t, secondID)
}

func TestSendBatchReturnsDatabaseError(t *testing.T) {
	for _, c := range []struct {
		name, alter, code, wrap string
		reply                   error
		published               []uuid.UUID
	}{
		{"đọc dòng", `REVOKE UPDATE ON identity.outbox FROM identity_app`, "42501", "outbox: đọc sự kiện chờ gửi", nil, nil},
		{"đánh dấu đã gửi", `ALTER TABLE identity.outbox ADD CHECK (sent_at IS NULL)`, "23514", "outbox: đánh dấu đã gửi", nil, []uuid.UUID{firstID}},
		{"lùi lần gửi", `ALTER TABLE identity.outbox ADD CHECK (attempt_count = 0)`, "23514", "outbox: lùi lần gửi", errors.New("broker từ chối"), []uuid.UUID{firstID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newRelayEnv(t)
			e.insert(t, firstID, "Ánh", 0, -time.Second)
			e.insert(t, secondID, "Đức", 0, -time.Second)
			first, second := e.state(t, firstID), e.state(t, secondID)
			e.alter(t, c.alter)
			logs := captureLogs(t)
			pub := &fakePublisher{reply: failFor(firstID, c.reply)}

			sent, err := e.relay(pub).SendBatch(testContext(t))
			var pgErr *pgconn.PgError
			if sent != 0 || !errors.As(err, &pgErr) || pgErr.Code != c.code || !strings.Contains(err.Error(), c.wrap) {
				t.Fatalf("SendBatch = %d, %v, muốn 0 và lỗi %s %q", sent, err, c.code, c.wrap)
			}
			pub.wantIDs(t, c.published...)
			e.wantUnchanged(t, firstID, first)
			e.wantUnchanged(t, secondID, second)
			if logs.Len() != 0 {
				t.Errorf("log = %s, muốn không log kết quả chưa được ghi", logs)
			}
		})
	}
}

func TestSendBatchLogsResultWithoutBody(t *testing.T) {
	t.Run("đã gửi", func(t *testing.T) {
		e := newRelayEnv(t)
		e.insert(t, firstID, "Ánh", 0, -time.Second)
		logs := captureLogs(t)
		wantBatch(t, e.relay(&fakePublisher{}), 1)
		line := wantLog(t, logs, "INFO")
		if line["msg"] != "sự kiện đã gửi" {
			t.Errorf("msg = %v, muốn sự kiện đã gửi", line["msg"])
		}
		wantEventFields(t, logs, line, firstID)
	})
	t.Run("bị từ chối", func(t *testing.T) {
		e := newRelayEnv(t)
		e.insert(t, secondID, "Đức", 0, -time.Second)
		logs := captureLogs(t)
		wantBatch(t, e.relay(&fakePublisher{reply: failFor(secondID, errors.New("broker từ chối"))}), 0)
		line := wantLog(t, logs, "WARN")
		if line["err"] != "broker từ chối" {
			t.Errorf("err = %v, muốn broker từ chối", line["err"])
		}
		wantEventFields(t, logs, line, secondID)
	})
}

// batch là một kết quả định sẵn của nguồn lô giả.
type batch struct {
	sent int
	err  error
}

// startRun chạy run với các lô định sẵn (hết thì trả lô rỗng). starts nhận
// thời điểm bắt đầu từng lô, tính từ lúc chạy; done đóng khi run trả về.
func startRun(ctx context.Context, batches ...batch) (starts *[]time.Duration, done chan struct{}) {
	starts, done = new([]time.Duration), make(chan struct{})
	begin := time.Now()
	go func() {
		defer close(done)
		run(ctx, func(context.Context) (int, error) {
			i := len(*starts)
			*starts = append(*starts, time.Since(begin))
			if i < len(batches) {
				return batches[i].sent, batches[i].err
			}
			return 0, nil
		})
	}()
	return starts, done
}

func wantStopped(t *testing.T, done <-chan struct{}) {
	t.Helper()
	synctest.Wait()
	select {
	case <-done:
	default:
		t.Fatal("Run không trả về khi ctx hủy")
	}
}

func TestRunPacing(t *testing.T) {
	down := batch{0, ErrUnavailable}
	for _, c := range []struct {
		name    string
		batches []batch
		watch   time.Duration
		want    []time.Duration // giây bắt đầu từng lô
	}{
		{"nghỉ 1 giây giữa các lô", []batch{{0, nil}, {49, nil}}, 3 * time.Second, []time.Duration{0, 1, 2, 3}},
		{"lô đủ 50 chạy tiếp ngay", []batch{{50, nil}, {50, nil}, {3, nil}}, time.Second, []time.Duration{0, 0, 0, 1}},
		{"lỗi nghỉ lùi dần tối đa 30 giây", []batch{down, down, down, down, down, down, down}, 91 * time.Second,
			[]time.Duration{0, 1, 3, 7, 15, 31, 61, 91}},
		{"thành công đưa về 1 giây", []batch{down, down, {1, nil}, down, {50, nil}, down}, 7 * time.Second,
			[]time.Duration{0, 1, 3, 4, 5, 5, 6, 7}},
	} {
		t.Run(c.name, func(t *testing.T) {
			captureLogs(t)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				starts, done := startRun(ctx, c.batches...)
				synctest.Sleep(c.watch)
				var got []time.Duration
				for _, d := range *starts {
					got = append(got, d/time.Second)
				}
				if !slices.Equal(got, c.want) {
					t.Errorf("lô bắt đầu ở giây %d, muốn %d", got, c.want)
				}
				cancel()
				wantStopped(t, done)
				if len(*starts) != len(c.want) {
					t.Errorf("chạy thêm lô sau khi ctx hủy: %v", *starts)
				}
			})
		})
	}
}

func TestRunLogsBatchError(t *testing.T) {
	logs := captureLogs(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		_, done := startRun(ctx, batch{0, ErrUnavailable})
		synctest.Wait()
		cancel()
		wantStopped(t, done)
	})
	if line := wantLog(t, logs, "WARN"); line["err"] != ErrUnavailable.Error() {
		t.Errorf("err = %v, muốn %v", line["err"], ErrUnavailable)
	}
}

func TestRunReturnsWithoutBatchWhenAlreadyCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		starts, done := startRun(ctx)
		wantStopped(t, done)
		if len(*starts) != 0 {
			t.Errorf("chạy %d lô dù ctx đã hủy", len(*starts))
		}
	})
}

func TestRunCancelledDuringBatchDoesNotWarn(t *testing.T) {
	logs := captureLogs(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			run(ctx, func(ctx context.Context) (int, error) {
				<-ctx.Done()
				return 0, ctx.Err()
			})
		}()
		synctest.Wait()
		cancel()
		wantStopped(t, done)
	})
	if logs.Len() != 0 {
		t.Errorf("log = %s, muốn không cảnh báo khi dừng bình thường", logs)
	}
}

func TestRunSendsStoredEvents(t *testing.T) {
	e := newRelayEnv(t)
	e.insert(t, firstID, "Ánh", 0, -time.Second)
	e.insert(t, secondID, "Đức", 0, -time.Second)
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	// Hủy khi sự kiện hai đang gửi: sự kiện một đã chắc chắn được đánh dấu.
	pub := &fakePublisher{reply: func(_ context.Context, m Message) error {
		if m.ID == secondID {
			cancel()
		}
		return nil
	}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.relay(pub).Run(ctx)
	}()
	select {
	case <-done:
	case <-time.After(testWait):
		t.Fatal("Run không trả về khi ctx hủy")
	}
	pub.wantIDs(t, firstID, secondID)
	e.wantSent(t, firstID)
}
