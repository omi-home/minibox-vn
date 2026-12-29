package inbox

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/httpx"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/templates/service/database"

	"uuid"
)

const (
	// testWait chặn trên cho mọi lần chờ, để test hỏng thay vì treo.
	testWait = 30 * time.Second

	testEvent       = "identity.AccountRegistered.v1"
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testTraceparent = "00-" + testTraceID + "-00f067aa0ba902b7-01"
)

// Hai message id theo đúng thứ tự sắp xếp.
var (
	firstID  = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	secondID = uuid.MustParse("01900000-0000-7000-8000-000000000002")
)

// env là schema sample đã migrate, truy cập bằng role sample_app.
type env struct {
	db   *pgtest.DB
	pool *pgxpool.Pool
	tx   *uow.UnitOfWork
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &env{db: db, pool: pool, tx: uow.New(pool)}
}

// testContext trả context có hạn chót testWait.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

func message(id uuid.UUID, body string) Message {
	return Message{ID: id, Event: testEvent, Body: []byte(body), Traceparent: testTraceparent}
}

// saveItem là Handler ghi một dòng sample_item có name là body của message.
func saveItem(ctx context.Context, m Message) error {
	_, err := uow.Tx(ctx).Exec(ctx, `INSERT INTO sample_item (id, name, created_at, updated_at)
		VALUES ($1, $2, now(), now())`, uuid.NewV7(), string(m.Body))
	return err
}

// recorder ghi lại các message mà Handler nhận, an toàn khi gọi song song.
type recorder struct {
	mu  sync.Mutex
	got []Message
}

// wrap trả Handler ghi lại message rồi gọi next.
func (r *recorder) wrap(next Handler) Handler {
	return func(ctx context.Context, m Message) error {
		r.mu.Lock()
		r.got = append(r.got, m)
		r.mu.Unlock()
		return next(ctx, m)
	}
}

// want so các message Handler đã nhận, đúng thứ tự và nội dung.
func (r *recorder) want(t *testing.T, want ...Message) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !reflect.DeepEqual(r.got, want) {
		t.Errorf("handler nhận %v, muốn %v", r.got, want)
	}
}

// texts trả cột chữ duy nhất của câu truy vấn sql.
func (e *env) texts(t *testing.T, sql string) []string {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// wantInbox so id và tên sự kiện của mọi dòng inbox, sắp theo id.
func (e *env) wantInbox(t *testing.T, ids ...uuid.UUID) {
	t.Helper()
	var want []string
	for _, id := range ids {
		want = append(want, id.String()+" "+testEvent)
	}
	if got := e.texts(t, `SELECT id::text || ' ' || event_name FROM inbox ORDER BY id`); !slices.Equal(got, want) {
		t.Errorf("inbox = %q, muốn %q", got, want)
	}
}

// wantItems so name của mọi dòng sample_item, sắp theo tên.
func (e *env) wantItems(t *testing.T, want ...string) {
	t.Helper()
	if got := e.texts(t, `SELECT name FROM sample_item ORDER BY name COLLATE "C"`); !slices.Equal(got, want) {
		t.Errorf("sample_item = %q, muốn %q", got, want)
	}
}

// wantSQLState kiểm err mang đúng SQLSTATE code.
func wantSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("err = %v, muốn SQLSTATE %s", err, code)
	}
}

func TestHandleOnceRunsEachMessage(t *testing.T) {
	e := setup(t)
	ctx := testContext(t)
	var rec recorder
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: rec.wrap(saveItem)})
	first, second := message(firstID, "Ánh"), message(secondID, "Đức")

	for _, m := range []Message{first, second} {
		if err := p.handleOnce(ctx, m); err != nil {
			t.Fatalf("handleOnce %s: %v", m.ID, err)
		}
	}

	rec.want(t, first, second)
	e.wantInbox(t, firstID, secondID)
	e.wantItems(t, "Ánh", "Đức")
}

func TestHandleOnceSkipsRepeatedID(t *testing.T) {
	e := setup(t)
	ctx := testContext(t)
	var rec recorder
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: rec.wrap(saveItem)})
	first := message(firstID, "Ánh")

	if err := p.handleOnce(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := p.handleOnce(ctx, message(firstID, "Đức")); err != nil {
		t.Fatalf("gửi lại một id: err = %v, muốn nil", err)
	}

	rec.want(t, first)
	e.wantInbox(t, firstID)
	e.wantItems(t, "Ánh")
}

// TestHandleOnceHandlerErrorRollsBack kiểm handler lỗi không để lại gì, nên
// lần gửi lại cùng id vẫn được xử lý.
func TestHandleOnceHandlerErrorRollsBack(t *testing.T) {
	e := setup(t)
	ctx := testContext(t)
	boom := errors.New("boom")
	failing := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: func(ctx context.Context, m Message) error {
		return errors.Join(saveItem(ctx, m), boom)
	}})

	err := failing.handleOnce(ctx, message(firstID, "Ánh"))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, muốn lỗi của handler", err)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		t.Errorf("handler chưa ghi được dữ liệu trước khi lỗi: %v", err)
	}
	e.wantInbox(t)
	e.wantItems(t)

	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: saveItem})
	if err := p.handleOnce(ctx, message(firstID, "Đức")); err != nil {
		t.Fatalf("gửi lại sau lỗi: %v", err)
	}
	e.wantInbox(t, firstID)
	e.wantItems(t, "Đức")
}

// TestHandleOnceConcurrentSameID giữ lần xử lý một trong handler cho tới khi
// lần hai chờ khóa của dòng inbox.
func TestHandleOnceConcurrentSameID(t *testing.T) {
	boom := errors.New("boom")
	for _, c := range []struct {
		name string
		end  error // kết quả handler của lần một
		ran  bool  // handler của lần hai có chạy không
		item string
	}{
		{"lần một xong thì lần hai bỏ qua", nil, false, "Ánh"},
		{"lần một rollback thì lần hai xử lý", boom, true, "Đức"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			ctx := testContext(t)
			entered, release := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			t.Cleanup(finish)
			held := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: func(ctx context.Context, m Message) error {
				close(entered)
				<-release
				return errors.Join(saveItem(ctx, m), c.end)
			}})
			var rec recorder
			other := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: rec.wrap(saveItem)})
			second := message(firstID, "Đức")

			firstErr, secondErr := make(chan error, 1), make(chan error, 1)
			go func() { firstErr <- held.handleOnce(ctx, message(firstID, "Ánh")) }()
			select {
			case <-entered:
			case err := <-firstErr:
				t.Fatalf("lần một kết thúc trước khi vào handler: %v", err)
			}
			go func() { secondErr <- other.handleOnce(ctx, second) }()
			testwait.Until(t, testWait, "lần hai chờ khóa", func() bool {
				var n int
				if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n == 1
			})
			finish()

			if err := <-firstErr; !errors.Is(err, c.end) {
				t.Errorf("lần một: err = %v, muốn %v", err, c.end)
			}
			if err := <-secondErr; err != nil {
				t.Errorf("lần hai: err = %v, muốn nil", err)
			}
			if c.ran {
				rec.want(t, second)
			} else {
				rec.want(t)
			}
			e.wantInbox(t, firstID)
			e.wantItems(t, c.item)
		})
	}
}

func TestProcessCarriesMessageTrace(t *testing.T) {
	e := setup(t)
	var got string
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: func(ctx context.Context, m Message) error {
		got = httpx.TraceID(ctx)
		return saveItem(ctx, m)
	}})
	if err := p.Process(testContext(t), message(firstID, "Ánh")); err != nil {
		t.Fatal(err)
	}
	if got != testTraceID {
		t.Errorf("trace_id trong handler = %q, muốn %q", got, testTraceID)
	}
	e.wantInbox(t, firstID)
	e.wantItems(t, "Ánh")
}

// TestProcessInvalidTraceSharesNewTrace kiểm message có trace hỏng: handler và
// log vẫn mang cùng một trace mới.
func TestProcessInvalidTraceSharesNewTrace(t *testing.T) {
	e := setup(t)
	logs := captureLogs(t)
	var got string
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: func(ctx context.Context, _ Message) error {
		got = httpx.TraceID(ctx)
		return ErrMalformed
	}})
	m := message(firstID, "Ánh")
	m.Traceparent = "hỏng"

	if err := p.Process(testContext(t), m); !errors.Is(err, ErrDeadLetter) {
		t.Errorf("err = %v, muốn ErrDeadLetter", err)
	}
	records := logRecords(t, logs)
	if len(records) != 1 || got == "" || records[0]["trace_id"] != got {
		t.Errorf("log = %v, muốn một dòng có trace_id %q của handler", records, got)
	}
	e.wantInbox(t)
}

// TestProcessPanicRollsBack cho ping hủy ctx để Process dừng ngay sau lần lỗi
// đầu, không phải chờ thử lại.
func TestProcessPanicRollsBack(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	pings := 0
	ping := func(context.Context) error {
		pings++
		cancel()
		return errPing
	}
	var saveErr error
	p := NewProcessor(e.tx, ping, map[string]Handler{testEvent: func(ctx context.Context, m Message) error {
		saveErr = saveItem(ctx, m)
		panic("boom")
	}})

	if err := p.Process(ctx, message(firstID, "Ánh")); !errors.Is(err, context.Canceled) || errors.Is(err, ErrDeadLetter) {
		t.Errorf("err = %v, muốn context.Canceled, không phải ErrDeadLetter", err)
	}
	if saveErr != nil {
		t.Errorf("handler chưa ghi được dữ liệu trước khi panic: %v", saveErr)
	}
	if pings != 1 {
		t.Errorf("ping chạy %d lần, muốn 1", pings)
	}
	e.wantInbox(t)
	e.wantItems(t)
}

// TestPanicStackSurvivesRollback kiểm nơi panic vẫn còn trong lỗi sau khi uow
// rollback và ném lại panic.
func TestPanicStackSurvivesRollback(t *testing.T) {
	e := setup(t)
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: func(context.Context, Message) error {
		panicInHandler()
		return nil
	}})
	wantPanicError(t, protect(testContext(t), message(firstID, "Ánh"), p.handleOnce))
	e.wantInbox(t)
}

func TestHandleOnceUnknownEvent(t *testing.T) {
	e := setup(t)
	var rec recorder
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{testEvent: rec.wrap(saveItem)})
	m := message(firstID, "Ánh")
	m.Event = "identity.AccountRegistered.v2"

	if err := p.handleOnce(testContext(t), m); !errors.Is(err, ErrMalformed) {
		t.Errorf("err = %v, muốn ErrMalformed", err)
	}
	rec.want(t)
	e.wantInbox(t)
	e.wantItems(t)
}

// TestHandleOnceInsertError dùng tên sự kiện có byte 0, thứ PostgreSQL từ chối
// ở cột text, để câu ghi inbox lỗi.
func TestHandleOnceInsertError(t *testing.T) {
	e := setup(t)
	const badEvent = "identity.\x00"
	var rec recorder
	p := NewProcessor(e.tx, e.pool.Ping, map[string]Handler{badEvent: rec.wrap(saveItem)})
	m := message(firstID, "Ánh")
	m.Event = badEvent

	wantSQLState(t, p.handleOnce(testContext(t), m), "22021")
	rec.want(t)
	e.wantInbox(t)
	e.wantItems(t)
}

// insertAged chèn một dòng inbox có created_at cách now() đúng days ngày.
func (e *env) insertAged(t *testing.T, id uuid.UUID, days int) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO inbox (id, event_name, created_at, updated_at)
		VALUES ($1, $2, now() - make_interval(days => $3), now())`, id, testEvent, days); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeDeletesOldRows(t *testing.T) {
	e := setup(t)
	e.insertAged(t, firstID, 31)
	e.insertAged(t, secondID, 29)

	if err := Purge(testContext(t), e.tx); err != nil {
		t.Fatal(err)
	}
	e.wantInbox(t, secondID)
}

func TestPurgeErrorKeepsRows(t *testing.T) {
	e := setup(t)
	ctx := testContext(t)
	e.insertAged(t, firstID, 31)
	conn, err := pgx.Connect(ctx, e.db.MigratorURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `REVOKE DELETE ON sample.inbox FROM sample_app`); err != nil {
		t.Fatal(err)
	}

	wantSQLState(t, Purge(ctx, e.tx), "42501")
	e.wantInbox(t, firstID)
}
