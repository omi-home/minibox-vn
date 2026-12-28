package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/currentuser"
	"minibox/pkg/idempotency"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
)

// TestIdempotentRejectsBadRequest kiểm yêu cầu không nhận dạng được bị chặn
// trước khi mở transaction (store nil) và trước handler.
func TestIdempotentRejectsBadRequest(t *testing.T) {
	setRoute(t, "TestOnce", access{once: &once{status: http.StatusOK}})
	var unsupported *json.UnsupportedTypeError
	for _, c := range []struct {
		name, key string
		request   any
		match     func(error) bool
	}{
		{"khóa hỏng", "abc", "Ánh", func(err error) bool { return errors.Is(err, errInvalidRequest) }},
		{"nội dung không băm được", uuid.New().String(), make(chan int), func(err error) bool { return errors.As(err, &unsupported) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			next := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
				t.Error("handler vẫn chạy")
				return nil, nil
			}
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.Header.Set("Idempotency-Key", c.key)
			resp, err := idempotent(nil)(next, "TestOnce")(r.Context(), httptest.NewRecorder(), r, c.request)
			if resp != nil || !c.match(err) {
				t.Errorf("resp = %v, err = %v", resp, err)
			}
		})
	}
}

// TestIdempotentStoresBody kiểm route có nội dung không phải bí mật: lần gửi
// trùng nhận lại mã và nội dung của lần đầu; nội dung không lưu được thì
// không giữ khóa.
func TestIdempotentStoresBody(t *testing.T) {
	setRoute(t, "TestOnce", access{once: &once{status: http.StatusCreated}})
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	user := currentuser.User{ID: uuid.NewV7()}
	if _, err := pool.Exec(ctx, `INSERT INTO account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES ($1, 'staff', 'anh@x.vn', 'anh@x.vn', 'Ánh', 'active', now(), now())`, user.ID); err != nil {
		t.Fatal(err)
	}

	calls := 0
	var answer any
	next := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
		calls++
		return answer, nil
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(currentuser.With(ctx, user))
	r.Header.Set("Idempotency-Key", uuid.New().String())
	call := func() (*httptest.ResponseRecorder, any, error) {
		w := httptest.NewRecorder()
		resp, err := idempotent(idempotency.New(uow.New(pool)))(next, "TestOnce")(r.Context(), w, r, "nội dung")
		return w, resp, err
	}

	answer = make(chan int)
	var unsupported *json.UnsupportedTypeError
	if _, resp, err := call(); resp != nil || !errors.As(err, &unsupported) {
		t.Fatalf("nội dung không lưu được: resp = %v, err = %v", resp, err)
	}
	answer = map[string]string{"name": "Ánh"}
	if w, resp, err := call(); err != nil || resp == nil || w.Body.Len() != 0 {
		t.Fatalf("lần đầu: resp = %v, err = %v, tự ghi %q", resp, err, w.Body)
	}
	w, resp, err := call()
	if err != nil || resp != nil {
		t.Fatalf("lần gửi trùng: resp = %v, err = %v", resp, err)
	}
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	if w.Code != http.StatusCreated || w.Header().Get("Content-Type") != "application/json" || len(got) != 1 || got["name"] != "Ánh" {
		t.Errorf("lần gửi trùng = %d %q %v", w.Code, w.Header().Get("Content-Type"), got)
	}
	if calls != 2 {
		t.Errorf("handler chạy %d lần, muốn 2 (lần lỗi và lần đầu)", calls)
	}
}
