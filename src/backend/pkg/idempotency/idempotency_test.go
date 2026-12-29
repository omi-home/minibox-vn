package idempotency

import (
	"context"
	"encoding/json"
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
	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"

	"uuid"
)

// testWait chặn trên cho mọi lần chờ, để test hỏng thay vì treo.
const testWait = 30 * time.Second

type operation = func(ctx context.Context) ([]byte, error)

// env là Store chạy trên database đã migrate, có sẵn hai tài khoản.
type env struct {
	pool     *pgxpool.Pool
	store    *Store
	anh, duc uuid.UUID
	fault    *fault
}

// fault làm câu SQL trùng với sql thất bại trước khi gửi tới PostgreSQL.
type fault struct{ sql string }

func (f *fault) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if f.sql == "" || q.SQL != f.sql {
		return ctx
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	return ctx
}

func (*fault) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func setup(t *testing.T) *env {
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
	cfg, err := pgxpool.ParseConfig(db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{anh: uuid.NewV7(), duc: uuid.NewV7(), fault: &fault{}}
	cfg.ConnConfig.Tracer = e.fault
	e.pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.pool.Close)
	if _, err := e.pool.Exec(ctx, `INSERT INTO account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES ($1, 'staff', 'anh@x.vn', 'anh@x.vn', 'Ánh', 'active', now(), now()),
		       ($2, 'staff', 'duc@x.vn', 'duc@x.vn', 'Đức', 'active', now(), now())`, e.anh, e.duc); err != nil {
		t.Fatal(err)
	}
	e.store = New(uow.New(e.pool))
	return e
}

// write trả thao tác ghi một dòng audit_log mang name rồi trả body.
func write(name, body string) operation {
	return func(ctx context.Context) ([]byte, error) {
		err := audit.Writer{}.Write(ctx, audit.Entry{
			Action: "staff_locked",
			Target: audit.Party{Kind: "account", ID: uuid.NewV7(), Name: name},
		})
		if body == "" {
			return nil, err
		}
		return []byte(body), err
	}
}

// wantLog so target_name của mọi dòng audit_log, sắp theo tên.
func (e *env) wantLog(t *testing.T, want ...string) {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT target_name FROM audit_log ORDER BY target_name COLLATE "C"`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit_log = %q, muốn %q", got, want)
	}
}

func (e *env) wantKeys(t *testing.T, want int) {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM idempotency_key`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Errorf("idempotency_key có %d dòng, muốn %d", n, want)
	}
}

type result struct {
	body     []byte
	replayed bool
	err      error
}

// do gọi Store.Do với hạn chót testWait.
func (e *env) do(r Request, fn operation) result {
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	defer cancel()
	body, replayed, err := e.store.Do(ctx, r, fn)
	return result{body, replayed, err}
}

// want kiểm lần gọi thành công, body so theo nghĩa JSON; want rỗng nghĩa là body nil.
func (r result) want(t *testing.T, body string, replayed bool) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("Do: %v", r.err)
	}
	if r.replayed != replayed {
		t.Errorf("replayed = %v, muốn %v", r.replayed, replayed)
	}
	if body == "" {
		if r.body != nil {
			t.Errorf("body = %q, muốn nil", r.body)
		}
		return
	}
	var got, want any
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s, muốn tương đương %s", r.body, body)
	}
}

// wantConflict kiểm lần gọi bị từ chối bằng Conflict mang code, không kèm kết quả.
func (r result) wantConflict(t *testing.T, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(r.err, &ae) || ae.Kind != apperr.Conflict || ae.Code != code {
		t.Fatalf("err = %v, muốn Conflict %s", r.err, code)
	}
	if r.body != nil || r.replayed {
		t.Errorf("bị từ chối mà vẫn trả body %q, replayed %v", r.body, r.replayed)
	}
}

func TestDoRunsOnceAndReplays(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"có body", `{"name": "Ánh",  "id": 1}`},
		{"không body", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}}

			first := e.do(r, write("Ánh", c.body))
			first.want(t, c.body, false)
			if string(first.body) != c.body {
				t.Errorf("body lần đầu = %q, muốn nguyên văn %q", first.body, c.body)
			}
			e.do(r, write("Đức", `{"id": 2}`)).want(t, c.body, true)
			e.wantLog(t, "Ánh")
			e.wantKeys(t, 1)
		})
	}
}

func TestDoErrorLeavesNothingAndRunsAgain(t *testing.T) {
	e := setup(t)
	r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}}
	// Lỗi hết hạn chờ khóa của chính fn không phải là khóa chống trùng đang bận.
	boom := &pgconn.PgError{Code: "55P03", Message: "boom"}

	got := e.do(r, func(ctx context.Context) ([]byte, error) {
		body, err := write("Ánh", `{"id": 1}`)(ctx)
		return body, errors.Join(err, boom)
	})
	if !errors.Is(got.err, boom) || errors.Is(got.err, ErrInProgress) {
		t.Fatalf("err = %v, muốn đúng lỗi của fn", got.err)
	}
	if got.body != nil || got.replayed {
		t.Errorf("fn lỗi mà vẫn trả body %q, replayed %v", got.body, got.replayed)
	}
	e.wantLog(t)
	e.wantKeys(t, 0)

	e.do(r, write("Đức", `{"id": 2}`)).want(t, `{"id": 2}`, false)
	e.wantLog(t, "Đức")
	e.wantKeys(t, 1)
}

func TestDoRejectsReusedKey(t *testing.T) {
	for _, withhold := range []bool{false, true} {
		e := setup(t)
		r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}, Withhold: withhold}
		e.do(r, write("Ánh", `{"id": 1}`)).want(t, `{"id": 1}`, false)

		other := r
		other.Hash = [32]byte{31: 1}
		e.do(other, write("Đức", `{"id": 2}`)).wantConflict(t, "idempotency_key_reused")
		e.wantLog(t, "Ánh")
		e.wantKeys(t, 1)
	}
}

func TestDoSeparatesAccounts(t *testing.T) {
	e := setup(t)
	key := uuid.NewV7()
	anh := Request{AccountID: e.anh, Key: key, Hash: [32]byte{1}}
	duc := Request{AccountID: e.duc, Key: key, Hash: [32]byte{2}}

	e.do(anh, write("Ánh", `{"id": 1}`)).want(t, `{"id": 1}`, false)
	e.do(duc, write("Đức", `{"id": 2}`)).want(t, `{"id": 2}`, false)
	e.do(anh, write("x", "")).want(t, `{"id": 1}`, true)
	e.do(duc, write("x", "")).want(t, `{"id": 2}`, true)
	e.wantLog(t, "Ánh", "Đức")
}

func TestDoWithholdsBody(t *testing.T) {
	e := setup(t)
	r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}, Withhold: true}

	e.do(r, write("Ánh", `{"link": "bí mật"}`)).want(t, `{"link": "bí mật"}`, false)
	var isNull bool
	if err := e.pool.QueryRow(context.Background(),
		`SELECT response_body IS NULL FROM idempotency_key WHERE request_key = $1`, r.Key).Scan(&isNull); err != nil {
		t.Fatal(err)
	}
	if !isNull {
		t.Error("response_body phải null khi Withhold")
	}
	e.do(r, write("Đức", `{"id": 2}`)).wantConflict(t, "idempotency_result_withheld")
	e.wantLog(t, "Ánh")
}

// startHeld chạy request một trong goroutine và trả về khi fn của nó đã ghi
// nhật ký và đang giữ khóa. finish cho fn trả end; kết quả tới qua done.
func (e *env) startHeld(t *testing.T, r Request, end error) (finish func(), done <-chan result) {
	t.Helper()
	held, release, out := make(chan struct{}), make(chan struct{}), make(chan result, 1)
	finish = sync.OnceFunc(func() { close(release) })
	t.Cleanup(finish)
	go func() {
		out <- e.do(r, func(ctx context.Context) ([]byte, error) {
			body, err := write("Ánh", `{"id": 1}`)(ctx)
			if err != nil {
				return nil, err
			}
			close(held)
			select {
			case <-release:
				return body, end
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	}()
	select {
	case <-held:
	case got := <-out:
		t.Fatalf("request một kết thúc trước khi giữ khóa: %v", got.err)
	}
	return finish, out
}

func TestDoConcurrentWaitsForFirst(t *testing.T) {
	boom := errors.New("boom")
	for _, c := range []struct {
		name     string
		end      error
		body     string
		replayed bool
		log      string
	}{
		{"request một xong", nil, `{"id": 1}`, true, "Ánh"},
		{"request một rollback", boom, `{"id": 2}`, false, "Đức"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			e.store.lockWait = testWait
			r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}}
			finish, first := e.startHeld(t, r, c.end)

			second := make(chan result, 1)
			go func() { second <- e.do(r, write("Đức", `{"id": 2}`)) }()
			testwait.Until(t, testWait, "request hai chờ khóa", func() bool {
				var n int
				if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n == 1
			})
			finish()

			if got := <-first; !errors.Is(got.err, c.end) {
				t.Errorf("request một: err = %v, muốn %v", got.err, c.end)
			}
			(<-second).want(t, c.body, c.replayed)
			e.wantLog(t, c.log)
			e.wantKeys(t, 1)
		})
	}
}

func TestDoGivesUpWhileFirstRuns(t *testing.T) {
	e := setup(t)
	e.store.lockWait = 50 * time.Millisecond
	r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}}
	finish, first := e.startHeld(t, r, nil)

	e.do(r, write("Đức", `{"id": 2}`)).wantConflict(t, "idempotency_in_progress")
	finish()
	(<-first).want(t, `{"id": 1}`, false)
	e.wantLog(t, "Ánh")
}

func TestNewWaitsFiveSeconds(t *testing.T) {
	if got := New(nil).lockWait; got != 5*time.Second {
		t.Errorf("hạn chờ mặc định = %s, muốn 5s", got)
	}
}

func TestDoLockTimeoutDoesNotReachOperation(t *testing.T) {
	e := setup(t)
	var got string
	res := e.do(Request{AccountID: e.anh, Key: uuid.NewV7()}, func(ctx context.Context) ([]byte, error) {
		return nil, uow.Tx(ctx).QueryRow(ctx, `SHOW lock_timeout`).Scan(&got)
	})
	res.want(t, "", false)
	if got != "0" {
		t.Errorf("lock_timeout trong fn = %q, muốn 0", got)
	}
}

func TestDoExpiry(t *testing.T) {
	first, other := [32]byte{1}, [32]byte{2}
	for _, c := range []struct {
		name, age, body string
		hash            [32]byte
		expired         bool
	}{
		{"quá 24 giờ", "24 hours 1 second", `{"id": 2}`, first, true},
		{"quá 24 giờ, lần mới không body", "24 hours 1 second", "", first, true},
		{"quá 24 giờ, khác Hash", "24 hours 1 second", `{"id": 2}`, other, true},
		{"23 giờ 59 phút", "23 hours 59 minutes", `{"id": 2}`, first, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			e := setup(t)
			r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: first}
			e.do(r, write("Ánh", `{"id": 1}`)).want(t, `{"id": 1}`, false)
			if _, err := e.pool.Exec(ctx, `UPDATE idempotency_key
				SET created_at = now() - $1::text::interval, updated_at = now() - $1::text::interval`, c.age); err != nil {
				t.Fatal(err)
			}

			r.Hash = c.hash
			got := e.do(r, write("Đức", c.body))
			if !c.expired {
				got.want(t, `{"id": 1}`, true)
				e.wantLog(t, "Ánh")
				return
			}
			got.want(t, c.body, false)
			// Khóa mới sống thêm 24 giờ với Hash và body mới.
			e.do(r, write("x", `{"id": 3}`)).want(t, c.body, true)
			e.wantLog(t, "Ánh", "Đức")
			e.wantKeys(t, 1)
			var fresh bool
			if err := e.pool.QueryRow(ctx, `SELECT updated_at = created_at AND updated_at > now() - interval '1 hour'
				FROM idempotency_key`).Scan(&fresh); err != nil {
				t.Fatal(err)
			}
			if !fresh {
				t.Error("created_at và updated_at phải là lúc dùng lại khóa")
			}
		})
	}
}

func TestDoRejectsUnknownAccount(t *testing.T) {
	e := setup(t)
	got := e.do(Request{AccountID: uuid.NewV7(), Key: uuid.NewV7()}, write("Ánh", ""))
	var pgErr *pgconn.PgError
	if !errors.As(got.err, &pgErr) || pgErr.Code != "23503" {
		t.Errorf("err = %v, muốn SQLSTATE 23503", got.err)
	}
	if errors.Is(got.err, ErrInProgress) {
		t.Error("lỗi khác 55P03 không được thành ErrInProgress")
	}
	e.wantLog(t)
	e.wantKeys(t, 0)
}

func TestDoStopsWhenStatementFails(t *testing.T) {
	for _, c := range []struct {
		name, sql string
		replay    bool
	}{
		{"đặt hạn chờ", setLockTimeout, false},
		{"giữ khóa", claimKey, false},
		{"bỏ hạn chờ", resetLockTimeout, false},
		{"lưu body", saveBody, false},
		{"đọc khóa cũ", readKey, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			r := Request{AccountID: e.anh, Key: uuid.NewV7(), Hash: [32]byte{1}}
			var log []string
			if c.replay {
				e.do(r, write("Ánh", `{"id": 1}`)).want(t, `{"id": 1}`, false)
				log = []string{"Ánh"}
			}
			e.fault.sql = c.sql
			got := e.do(r, write("Đức", `{"id": 2}`))
			if !errors.Is(got.err, context.Canceled) {
				t.Errorf("err = %v, muốn lỗi của câu SQL", got.err)
			}
			if got.body != nil || got.replayed {
				t.Errorf("lỗi mà vẫn trả body %q, replayed %v", got.body, got.replayed)
			}
			e.wantLog(t, log...)
			e.wantKeys(t, len(log))
		})
	}
}
