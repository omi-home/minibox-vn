package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"minibox/pkg/apperr"
)

func TestWriteProblemStatus(t *testing.T) {
	cases := map[apperr.Kind]int{
		apperr.Validation: 400, apperr.Unauthorized: 401, apperr.Forbidden: 403,
		apperr.NotFound: 404, apperr.Conflict: 409, apperr.Gone: 410, apperr.Unavailable: 503,
	}
	for k, want := range cases {
		rec := httptest.NewRecorder()
		WriteProblem(rec, httptest.NewRequest("GET", "/", nil), apperr.New(k, "some_code", "chi tiết"))
		if rec.Code != want {
			t.Errorf("kind %d: status %d, want %d", k, rec.Code, want)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("content-type %q", ct)
		}
		var p map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if p["type"] != "urn:minibox:error:some_code" || p["code"] != "some_code" {
			t.Errorf("body %v", p)
		}
	}
}

func TestWriteProblemHidesPlainError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteProblem(rec, httptest.NewRequest("GET", "/", nil), errors.New("mật khẩu db = hunter2"))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRecoverHidesPanic(t *testing.T) {
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("bí mật-xyz") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "xyz") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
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
	if rec.Code != 413 {
		t.Fatalf("known length: %d", rec.Code)
	}
	// Body chunked, độ dài chưa biết.
	req := httptest.NewRequest("POST", "/", io.NopCloser(strings.NewReader("0123456789")))
	req.ContentLength = -1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("unknown length: %d", rec.Code)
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

func TestHealthReady(t *testing.T) {
	var fail error
	h := Health(func(context.Context) error { return fail })
	get := func(p string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		return rec.Code
	}
	if get("/health/live") != 200 || get("/health/ready") != 200 {
		t.Fatal("khỏe phải 200")
	}
	fail = errors.New("db down")
	if get("/health/ready") != 503 || get("/health/live") != 200 {
		t.Fatal("ready lỗi phải 503, live vẫn 200")
	}
}

func TestServeDrainsInflight(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	started := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("xong"))
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, addr, h) }()

	type res struct {
		body string
		err  error
	}
	rc := make(chan res, 1)
	go func() {
		var resp *http.Response
		var err error
		for range 50 {
			if resp, err = http.Get("http://" + addr + "/"); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			rc <- res{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		rc <- res{string(b), err}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request không tới handler")
	}
	cancel()
	r := <-rc
	if r.err != nil || r.body != "xong" {
		t.Fatalf("request đang chạy bị cắt: %q %v", r.body, r.err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v", err)
	}
}
