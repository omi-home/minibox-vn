// Khi chép mẫu: thay các use case trong setup, đường dẫn và dữ liệu mong đợi bằng của service mới.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/idempotency"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/app/command"
	"minibox/templates/service/internal/app/query"
	"minibox/templates/service/internal/store"
)

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// syncBuffer là bộ đệm log an toàn khi nhiều goroutine ghi.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// env là service mẫu chạy qua HTTP trên database thật.
type env struct {
	handler http.Handler
	keys    guardKeys
	pool    *pgxpool.Pool
	logs    *syncBuffer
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
		t.Fatalf("migrate sample: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	tx, keys := uow.New(pool), newGuardKeys(t)
	return &env{keys: keys, pool: pool, logs: logs, handler: NewHandler(Deps{
		Verifier:         authn.NewVerifierWithKeys(guardIssuer, "minibox", keys),
		CreateSampleItem: command.NewCreateSampleItem(tx, store.NewSampleItemRepo(pool), store.NewEventPublisher(), audit.Writer{}, realClock{}),
		ListSampleItems:  query.NewListSampleItems(tx, store.NewSampleItemReader()),
		Idempotency:      idempotency.New(tx),
		Ping:             pool.Ping,
	})}
}

// staff ký token của một nhân viên đã qua MFA với các quyền toàn hệ thống.
func (e *env) staff(t *testing.T, perms ...string) string {
	t.Helper()
	return e.keys.token(t, uuid.NewV7(), []string{"pwd", "mfa"}, map[string][]string{"*": perms})
}

// send gửi một request qua handler; edits chạy sau cùng nên test đổi hay bỏ được header.
func (e *env) send(t *testing.T, method, path, token string, body io.Reader, edits ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, body)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for _, edit := range edits {
		edit(r)
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

// create gửi yêu cầu tạo mặt hàng mẫu tên name với khóa chống trùng key.
func (e *env) create(t *testing.T, token string, key uuid.UUID, name string, edits ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		t.Fatal(err)
	}
	withKey := func(r *http.Request) { r.Header.Set("Idempotency-Key", key.String()) }
	return e.send(t, http.MethodPost, "/sample-items", token, bytes.NewReader(b), append([]func(*http.Request){withKey}, edits...)...)
}

// createdID kiểm response 201 chỉ có id và trả id đó.
func createdID(t *testing.T, w *httptest.ResponseRecorder) uuid.UUID {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusCreated || len(body) != 1 {
		t.Fatalf("tạo: %d %s, muốn 201 {id}", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", got)
	}
	id, err := uuid.Parse(body["id"])
	if err != nil {
		t.Fatalf("id %q: %v", body["id"], err)
	}
	return id
}

// wantProblem kiểm status, content type, type URN và code của một lỗi RFC 9457.
func wantProblem(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var p struct {
		Type, Code string
		Status     int
	}
	// Unmarshal cũng bắt trường hợp problem bị ghi hai lần.
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("%d, body %q: %v", w.Code, w.Body, err)
	}
	if w.Code != status || p.Status != status || p.Code != code || p.Type != "urn:minibox:error:"+code {
		t.Fatalf("%d %+v, muốn %d %q", w.Code, p, status, code)
	}
	if got := w.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q", got)
	}
}

// counts là số dòng của các bảng mà thao tác tạo ghi vào.
type counts struct{ items, audits, events, keys int }

func (e *env) counts(t *testing.T) counts {
	t.Helper()
	var c counts
	if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM sample_item), (SELECT count(*) FROM audit_log),
		(SELECT count(*) FROM outbox), (SELECT count(*) FROM idempotency_key)`).Scan(&c.items, &c.audits, &c.events, &c.keys); err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) wantCounts(t *testing.T, want counts) {
	t.Helper()
	if got := e.counts(t); got != want {
		t.Errorf("số dòng = %+v, muốn %+v", got, want)
	}
}

// TestCreateSampleItemWritesOneTrace kiểm tạo ghi một dòng dữ liệu, một dòng
// nhật ký và một dòng outbox, cùng trace_id của request.
func TestCreateSampleItemWritesOneTrace(t *testing.T) {
	e := setup(t)
	const trace = "4bf92f3577b34da6a3ce929d0e0e4736"
	actor := uuid.NewV7()
	token := e.keys.token(t, actor, []string{"pwd", "mfa"}, map[string][]string{"*": {"sample.item.manage"}})
	w := e.create(t, token, uuid.New(), " Hộp Ánh ", func(r *http.Request) {
		r.Header.Set("traceparent", "00-"+trace+"-00f067aa0ba902b7-01")
	})
	id := createdID(t, w)
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, muốn no-store", got)
	}
	e.wantCounts(t, counts{items: 1, audits: 1, events: 1, keys: 1})

	var name, auditTrace, eventTrace string
	var auditActor, target, eventItem uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT i.name, a.trace_id, a.actor_account_id, a.target_id,
		split_part(o.traceparent, '-', 2), (o.body->>'itemId')::uuid
		FROM sample_item i, audit_log a, outbox o WHERE i.id = $1`, id).
		Scan(&name, &auditTrace, &auditActor, &target, &eventTrace, &eventItem); err != nil {
		t.Fatal(err)
	}
	if name != "Hộp Ánh" || target != id || eventItem != id || auditActor != actor {
		t.Errorf("tên %q, nhật ký %s bởi %s, sự kiện %s; muốn %q, %s bởi %s", name, target, auditActor, eventItem, "Hộp Ánh", id, actor)
	}
	if auditTrace != trace || eventTrace != trace {
		t.Errorf("trace nhật ký %q, sự kiện %q; muốn %q", auditTrace, eventTrace, trace)
	}
}

// TestCreateSampleItemRejected kiểm mọi nhánh từ chối của thao tác tạo: đúng
// mã lỗi, không để lại dữ liệu, nhật ký, sự kiện hay khóa.
func TestCreateSampleItemRejected(t *testing.T) {
	e := setup(t)
	manage := map[string][]string{"*": {"sample.item.manage"}}
	mfa := []string{"pwd", "mfa"}
	ok := e.keys.token(t, uuid.NewV7(), mfa, manage)
	noMFA := e.keys.token(t, uuid.NewV7(), []string{"pwd"}, manage)
	readOnly := e.staff(t, "sample.item.read")
	scoped := e.keys.token(t, uuid.NewV7(), mfa, map[string][]string{"wh:kho-hn": {"sample.item.manage"}})
	header := func(name string, values ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[http.CanonicalHeaderKey(name)] = values }
	}
	const good = `{"name":"Ánh"}`

	for _, c := range []struct {
		name, token, body string
		edit              func(*http.Request)
		status            int
		code              string
	}{
		{"không token", "", good, nil, 401, "unauthorized"},
		{"token hỏng", "khong.phai.jwt", good, nil, 401, "unauthorized"},
		{"chưa MFA", noMFA, good, nil, 403, "mfa_required"},
		{"chỉ có quyền đọc", readOnly, good, nil, 403, "forbidden"},
		{"chỉ có quyền ở kho-hn", scoped, good, nil, 403, "forbidden"},
		{"tên toàn khoảng trắng", ok, `{"name":"   "}`, nil, 400, "sample_item_name_invalid"},
		{"tên 101 ký tự", ok, `{"name":"` + strings.Repeat("Đ", 101) + `"}`, nil, 400, "sample_item_name_invalid"},
		{"thiếu tên", ok, `{}`, nil, 400, "invalid_request"},
		{"tên không phải chuỗi", ok, `{"name":1}`, nil, 400, "invalid_request"},
		{"trường lạ", ok, `{"name":"Ánh","extra":"x"}`, nil, 400, "invalid_request"},
		{"không phải JSON", ok, `{`, nil, 400, "invalid_request"},
		{"không có body", ok, ``, nil, 400, "invalid_request"},
		{"thiếu khóa", ok, good, header("Idempotency-Key"), 400, "invalid_request"},
		{"khóa không phải UUID", ok, good, header("Idempotency-Key", "abc"), 400, "invalid_request"},
		{"hai khóa", ok, good, header("Idempotency-Key", uuid.New().String(), uuid.New().String()), 400, "invalid_request"},
		{"body quá 8 KiB", ok, `{"name":"` + strings.Repeat("a", 8<<10) + `"}`, nil, 413, "request_too_large"},
	} {
		t.Run(c.name, func(t *testing.T) {
			edits := []func(*http.Request){header("Idempotency-Key", uuid.New().String())}
			if c.edit != nil {
				edits = append(edits, c.edit)
			}
			w := e.send(t, http.MethodPost, "/sample-items", c.token, strings.NewReader(c.body), edits...)
			wantProblem(t, w, c.status, c.code)
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, muốn no-store", got)
			}
			e.wantCounts(t, counts{})
		})
	}
	t.Run("body quá 8 KiB, không có Content-Length", func(t *testing.T) {
		body := io.MultiReader(strings.NewReader(`{"name":"` + strings.Repeat("a", 8<<10) + `"}`))
		w := e.send(t, http.MethodPost, "/sample-items", ok, body, header("Idempotency-Key", uuid.New().String()))
		wantProblem(t, w, http.StatusRequestEntityTooLarge, "request_too_large")
		e.wantCounts(t, counts{})
	})
	if strings.Contains(e.logs.String(), `"level":"ERROR"`) {
		t.Errorf("lỗi nghiệp vụ bị log như lỗi hệ thống: %s", e.logs)
	}
}

// TestListSampleItems kiểm danh sách theo thứ tự tiếng Việt và đủ trường.
func TestListSampleItems(t *testing.T) {
	e := setup(t)
	reader, writer := e.staff(t, "sample.item.read"), e.staff(t, "sample.item.manage")
	if w := e.send(t, http.MethodGet, "/sample-items", reader, nil); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Errorf("danh sách trống: %d %s", w.Code, w.Body)
	}

	start := time.Now().Add(-time.Second)
	ids := map[string]string{}
	for _, name := range []string{"Đức", "Bình", "Ánh"} {
		ids[name] = createdID(t, e.create(t, writer, uuid.New(), name)).String()
	}
	w := e.send(t, http.MethodGet, "/sample-items", reader, nil)
	var body struct{ Items []map[string]string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
		t.Fatalf("danh sách: %d %s", w.Code, w.Body)
	}
	var names []string
	for _, item := range body.Items {
		names = append(names, item["name"])
		at, err := time.Parse(time.RFC3339Nano, item["createdAt"])
		if err != nil || at.Before(start) || at.After(time.Now()) {
			t.Errorf("createdAt của %s = %q", item["name"], item["createdAt"])
		}
		want := map[string]string{"id": ids[item["name"]], "name": item["name"], "createdAt": item["createdAt"]}
		if !reflect.DeepEqual(item, want) {
			t.Errorf("item = %v, muốn %v", item, want)
		}
	}
	if want := []string{"Ánh", "Bình", "Đức"}; !slices.Equal(names, want) {
		t.Errorf("thứ tự = %v, muốn %v", names, want)
	}
}

// TestListSampleItemsRejected kiểm các nhánh từ chối của thao tác đọc.
func TestListSampleItemsRejected(t *testing.T) {
	e := setup(t)
	read := []string{"sample.item.read"}
	for _, c := range []struct {
		name, token string
		status      int
		code        string
	}{
		{"không token", "", 401, "unauthorized"},
		{"chưa MFA", e.keys.token(t, uuid.NewV7(), []string{"pwd"}, map[string][]string{"*": read}), 403, "mfa_required"},
		{"chỉ có quyền ghi", e.staff(t, "sample.item.manage"), 403, "forbidden"},
		{"chỉ có quyền ở kho-hn", e.keys.token(t, uuid.NewV7(), []string{"pwd", "mfa"}, map[string][]string{"wh:kho-hn": read}), 403, "forbidden"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantProblem(t, e.send(t, http.MethodGet, "/sample-items", c.token, nil), c.status, c.code)
		})
	}
	e.wantCounts(t, counts{})
}

func TestUnknownPathIs404(t *testing.T) {
	h := NewHandler(Deps{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/khong-co", nil))
	wantProblem(t, w, http.StatusNotFound, "not_found")
}

// TestDatabaseErrorIs500 kiểm lỗi hệ thống được log kèm trace_id và không lộ chi tiết ra ngoài.
func TestDatabaseErrorIs500(t *testing.T) {
	e := setup(t)
	token := e.staff(t, "sample.item.read")
	e.pool.Close()
	const trace = "4bf92f3577b34da6a3ce929d0e0e4736"
	w := e.send(t, http.MethodGet, "/sample-items", token, nil, func(r *http.Request) {
		r.Header.Set("traceparent", "00-"+trace+"-00f067aa0ba902b7-01")
	})
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "closed pool") {
		t.Errorf("%d %s, muốn 500 không lộ chi tiết", w.Code, w.Body)
	}
	line := ""
	for l := range strings.Lines(e.logs.String()) {
		if strings.Contains(l, `"msg":"sample api"`) {
			line = l
		}
	}
	if !strings.Contains(line, "closed pool") || !strings.Contains(line, trace) {
		t.Errorf("log lỗi = %q, muốn có nguyên nhân và trace_id; toàn bộ log: %s", line, e.logs)
	}
}

func TestHealth(t *testing.T) {
	e := setup(t)
	if live, ready := e.send(t, "GET", "/health/live", "", nil), e.send(t, "GET", "/health/ready", "", nil); live.Code != 200 || ready.Code != 200 {
		t.Fatalf("có database: live = %d, ready = %d, muốn 200", live.Code, ready.Code)
	}
	e.pool.Close() // database không còn trả lời
	if got := e.send(t, "GET", "/health/ready", "", nil).Code; got != 503 {
		t.Errorf("ready khi database lỗi = %d, muốn 503", got)
	}
	if got := e.send(t, "GET", "/health/live", "", nil).Code; got != 200 {
		t.Errorf("live khi database lỗi = %d, muốn 200", got)
	}
}

func TestReadyWithoutPing(t *testing.T) {
	w := httptest.NewRecorder()
	NewHandler(Deps{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if w.Code != 200 {
		t.Errorf("ready khi không có Ping = %d, muốn 200", w.Code)
	}
}

// TestReadyLimitsPing kiểm Ping nhận ctx có hạn chờ readyTimeout.
func TestReadyLimitsPing(t *testing.T) {
	var left time.Duration
	h := NewHandler(Deps{Ping: func(ctx context.Context) error {
		if deadline, ok := ctx.Deadline(); ok {
			left = time.Until(deadline)
		}
		return nil
	}})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if left <= 0 || left > 2*time.Second {
		t.Errorf("hạn chờ của Ping = %v, muốn trong 2 giây", left)
	}
}
