// Khi chép mẫu: thay thao tác tạo mặt hàng mẫu bằng thao tác ghi của service mới.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"uuid"

	"minibox/pkg/currentuser"
	"minibox/pkg/idempotency"
	"minibox/pkg/uow"
)

// itemNames trả tên của mọi mặt hàng mẫu, nối theo thứ tự tạo.
func (e *env) itemNames(t *testing.T) string {
	t.Helper()
	var names string
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(name, ',' ORDER BY created_at), '') FROM sample_item`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	return names
}

// TestIdempotencyReplay kiểm gửi lại cùng khóa nhận đúng id cũ và không ghi
// thêm dòng nào; khóa chỉ có tác dụng với người đã dùng nó.
func TestIdempotencyReplay(t *testing.T) {
	e := setup(t)
	key, token := uuid.New(), e.staff(t, "sample.item.manage")
	first := createdID(t, e.create(t, token, key, "Ánh"))
	if again := createdID(t, e.create(t, token, key, "Ánh")); again != first {
		t.Errorf("gửi lại = %s, muốn id cũ %s", again, first)
	}
	e.wantCounts(t, counts{items: 1, audits: 1, events: 1, keys: 1})

	if other := createdID(t, e.create(t, e.staff(t, "sample.item.manage"), key, "Ánh")); other == first {
		t.Error("người khác dùng cùng khóa nhận kết quả của người đầu")
	}
	e.wantCounts(t, counts{items: 2, audits: 2, events: 2, keys: 2})
}

// TestIdempotencyKeyReused kiểm khóa đã dùng mà gửi tên khác thì bị 409, không ghi gì.
func TestIdempotencyKeyReused(t *testing.T) {
	e := setup(t)
	key, token := uuid.New(), e.staff(t, "sample.item.manage")
	createdID(t, e.create(t, token, key, "Ánh"))
	wantProblem(t, e.create(t, token, key, "Đức"), http.StatusConflict, "idempotency_key_reused")
	e.wantCounts(t, counts{items: 1, audits: 1, events: 1, keys: 1})
	if got := e.itemNames(t); got != "Ánh" {
		t.Errorf("mặt hàng = %q, muốn chỉ Ánh", got)
	}
}

// TestIdempotencyFailedFirstRunsAgain kiểm lần đầu lỗi không giữ khóa: sửa
// tên rồi gửi lại cùng khóa thì chạy như lần đầu.
func TestIdempotencyFailedFirstRunsAgain(t *testing.T) {
	e := setup(t)
	key, token := uuid.New(), e.staff(t, "sample.item.manage")
	wantProblem(t, e.create(t, token, key, "  "), http.StatusBadRequest, "sample_item_name_invalid")
	e.wantCounts(t, counts{})
	createdID(t, e.create(t, token, key, "Đức"))
	e.wantCounts(t, counts{items: 1, audits: 1, events: 1, keys: 1})
}

// TestIdempotencyChecksAccessBeforeReplay kiểm người đã mất quyền gửi lại khóa
// đã xong thì bị chặn, không nhận kết quả cũ.
func TestIdempotencyChecksAccessBeforeReplay(t *testing.T) {
	e := setup(t)
	key, actor, mfa := uuid.New(), uuid.NewV7(), []string{"pwd", "mfa"}
	createdID(t, e.create(t, e.keys.token(t, actor, mfa, map[string][]string{"*": {"sample.item.manage"}}), key, "Ánh"))
	lost := e.keys.token(t, actor, mfa, map[string][]string{"wh:kho-hn": {"sample.item.manage"}})
	wantProblem(t, e.create(t, lost, key, "Ánh"), http.StatusForbidden, "forbidden")
	e.wantCounts(t, counts{items: 1, audits: 1, events: 1, keys: 1})
}

// TestIdempotentKeysByOperation kiểm cùng khóa và cùng nội dung nhưng thao tác khác thì bị từ chối.
func TestIdempotentKeysByOperation(t *testing.T) {
	setRoute(t, "TestOnceA", access{onceStatus: http.StatusOK})
	setRoute(t, "TestOnceB", access{onceStatus: http.StatusOK})
	e := setup(t)
	calls := 0
	next := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
		calls++
		return map[string]string{"name": "Ánh"}, nil
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(currentuser.With(r.Context(), currentuser.User{ID: uuid.NewV7()}))
	r.Header.Set("Idempotency-Key", uuid.New().String())
	mw := idempotent(idempotency.New(uow.New(e.pool)))
	if _, err := mw(next, "TestOnceA")(r.Context(), httptest.NewRecorder(), r, "nội dung"); err != nil {
		t.Fatal(err)
	}
	if _, err := mw(next, "TestOnceB")(r.Context(), httptest.NewRecorder(), r, "nội dung"); !errors.Is(err, idempotency.ErrReused) {
		t.Errorf("thao tác khác: err = %v, muốn ErrReused", err)
	}
	if calls != 1 {
		t.Errorf("handler chạy %d lần, muốn 1", calls)
	}
}

// TestIdempotentRejectsBadRequest kiểm yêu cầu không nhận dạng được bị chặn
// trước handler và không để lại dòng khóa nào.
func TestIdempotentRejectsBadRequest(t *testing.T) {
	setRoute(t, "TestOnce", access{onceStatus: http.StatusOK})
	e := setup(t)
	signedIn := currentuser.With(context.Background(), currentuser.User{ID: uuid.NewV7()})
	var unsupported *json.UnsupportedTypeError
	for _, c := range []struct {
		name    string
		ctx     context.Context
		key     string
		request any
		match   func(error) bool
	}{
		{"khóa hỏng", signedIn, "abc", "Ánh", func(err error) bool { return errors.Is(err, errInvalidRequest) }},
		{"nội dung không băm được", signedIn, uuid.New().String(), make(chan int), func(err error) bool { return errors.As(err, &unsupported) }},
		{"không có người dùng", context.Background(), uuid.New().String(), "Ánh", func(err error) bool { return errors.Is(err, errNoUser) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			next := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
				t.Error("handler vẫn chạy")
				return "kết quả", nil
			}
			r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(c.ctx)
			r.Header.Set("Idempotency-Key", c.key)
			resp, err := idempotent(idempotency.New(uow.New(e.pool)))(next, "TestOnce")(r.Context(), httptest.NewRecorder(), r, c.request)
			if resp != nil || !c.match(err) {
				t.Errorf("resp = %v, err = %v", resp, err)
			}
			e.wantCounts(t, counts{})
		})
	}
}

// TestIdempotentUnsavableResponse kiểm nội dung không lưu được thì trả lỗi và không giữ khóa.
func TestIdempotentUnsavableResponse(t *testing.T) {
	setRoute(t, "TestOnce", access{onceStatus: http.StatusOK})
	e := setup(t)
	next := func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
		return make(chan int), nil
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r = r.WithContext(currentuser.With(r.Context(), currentuser.User{ID: uuid.NewV7()}))
	r.Header.Set("Idempotency-Key", uuid.New().String())
	resp, err := idempotent(idempotency.New(uow.New(e.pool)))(next, "TestOnce")(r.Context(), httptest.NewRecorder(), r, "nội dung")
	var unsupported *json.UnsupportedTypeError
	if resp != nil || !errors.As(err, &unsupported) {
		t.Errorf("resp = %v, err = %v; muốn lỗi mã hóa", resp, err)
	}
	e.wantCounts(t, counts{})
}
