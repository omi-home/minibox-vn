package httpx

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecoverHidesPanic(t *testing.T) {
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("bí mật-xyz") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "xyz") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// recoveryOrPanic chạy h và trả panic, nếu có.
func recoveryOrPanic(h http.Handler) (v any) {
	defer func() { v = recover() }()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	return nil
}

func TestRecoverRethrowsWrappedAbortHandler(t *testing.T) {
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(fmt.Errorf("bọc: %w", http.ErrAbortHandler))
	}))
	v := recoveryOrPanic(h)
	err, ok := v.(error)
	if !ok || !errors.Is(err, http.ErrAbortHandler) {
		t.Fatalf("panic bọc ErrAbortHandler phải ném tiếp, nhận %v", v)
	}
}

func TestLimitBody(t *testing.T) {
	h := LimitBody(8)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			WriteProblem(w, r, err)
		}
	}))
	// Content-Length đã biết.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader("0123456789")))
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), `"code":"request_too_large"`) {
		t.Fatalf("known length: %d %s", rec.Code, rec.Body)
	}
	// Body chunked, độ dài chưa biết.
	req := httptest.NewRequest("POST", "/", io.NopCloser(strings.NewReader("0123456789")))
	req.ContentLength = -1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), `"code":"request_too_large"`) {
		t.Fatalf("unknown length: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader("01234567")))
	if rec.Code != 200 {
		t.Fatalf("ok body: %d", rec.Code)
	}
}

func TestRequestLog(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	h := RequestLog(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	req := httptest.NewRequest("GET", "/a/b?token=SECRETQ", nil)
	req.Header.Set("Authorization", "Bearer SECRETA")
	req.Header.Set("Cookie", "s=SECRETC")
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)

	out := buf.String()
	for _, bad := range []string{"SECRET", "token="} {
		if strings.Contains(out, bad) {
			t.Errorf("log chứa %q: %s", bad, out)
		}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if m["method"] != "GET" || m["path"] != "/a/b" || m["status"] != float64(204) || m["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("log %v", m)
	}

	buf.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	_ = json.Unmarshal(buf.Bytes(), &m)
	if id, _ := m["trace_id"].(string); len(id) != 32 {
		t.Errorf("trace_id sinh mới = %q", id)
	}
}

func TestRecoverAbortsWhenAlreadyWritten(t *testing.T) {
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("nửa chừng"))
		panic("hỏng")
	}))
	rec := httptest.NewRecorder()
	defer func() {
		v := recover()
		err, ok := v.(error)
		if !ok || !errors.Is(err, http.ErrAbortHandler) {
			t.Fatalf("recover = %v, want http.ErrAbortHandler", v)
		}
		if strings.Contains(rec.Body.String(), "internal_error") {
			t.Fatalf("không được nối problem vào body: %s", rec.Body)
		}
	}()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
}

func TestRequestLogAbortedPanic(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	h := RequestLog(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		panic(http.ErrAbortHandler)
	}))
	func() {
		defer func() {
			v := recover()
			err, ok := v.(error)
			if !ok || !errors.Is(err, http.ErrAbortHandler) {
				t.Fatalf("panic phải được ném tiếp, recover = %v", v)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	}()
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["status"] != float64(500) || m["aborted"] != true {
		t.Errorf("log %v", m)
	}
}

func TestRequestLogSkipsHealth(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	h := RequestLog(Health(nil))
	for _, p := range []string{"/health/live", "/health/ready"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("health bị log: %s", logs.String())
	}

	for _, p := range []string{"/health/", "/health/live/x", "/health/readyx"} {
		logs.Reset()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
		if logs.Len() == 0 {
			t.Fatalf("%s không được bỏ qua log", p)
		}
	}
}

// validTrace kiểm tra id là 32 ký tự hex và không toàn số 0.
func validTrace(t *testing.T, id string) {
	t.Helper()
	if len(id) != 32 {
		t.Fatalf("trace id %q không đủ 32 ký tự", id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("trace id %q không phải hex: %v", id, err)
	}
	if id == strings.Repeat("0", 32) {
		t.Fatalf("trace id toàn số 0")
	}
}

func TestTraceparentRoundTrip(t *testing.T) {
	const valid = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	ctx := WithTraceparent(context.Background(), valid)
	if got := TraceID(ctx); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("TraceID = %q", got)
	}
	again := WithTraceparent(ctx, Traceparent(ctx))
	if got := TraceID(again); got != TraceID(ctx) {
		t.Fatalf("đi vòng giữ TraceID: %q, muốn %q", got, TraceID(ctx))
	}
}

func TestWithTraceparentInvalidMakesNewTrace(t *testing.T) {
	bad := map[string]string{
		"rỗng":           "",
		"sai định dạng":  "không-phải-traceparent",
		"thiếu phần":     "00-4bf92f3577b34da6a3ce929d0e0e4736",
		"không phải hex": "00-" + strings.Repeat("g", 32) + "-00f067aa0ba902b7-01",
		"toàn số 0":      "00-" + strings.Repeat("0", 32) + "-00f067aa0ba902b7-01",
	}
	seen := map[string]bool{}
	for name, h := range bad {
		id := TraceID(WithTraceparent(context.Background(), h))
		t.Run(name, func(t *testing.T) { validTrace(t, id) })
		if seen[id] {
			t.Fatalf("%s: trace id trùng", name)
		}
		if strings.Contains(h, id) {
			t.Fatalf("%s: trace id %q lấy từ đầu vào sai", name, id)
		}
		seen[id] = true
	}
}

func TestTraceparentWithoutTraceMakesNewTrace(t *testing.T) {
	tp := Traceparent(context.Background())
	parts := strings.Split(tp, "-")
	if len(parts) != 4 || parts[0] != "00" || parts[3] != "01" || len(parts[2]) != 16 {
		t.Fatalf("traceparent = %q", tp)
	}
	validTrace(t, parts[1])
	if _, err := hex.DecodeString(parts[2]); err != nil {
		t.Fatalf("span id %q không phải hex: %v", parts[2], err)
	}
}
