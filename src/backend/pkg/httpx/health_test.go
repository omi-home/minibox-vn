package httpx

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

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

func TestHealthRejectsNonGet(t *testing.T) {
	h := Health(nil)
	for _, tc := range []struct {
		method, path string
	}{
		{"POST", "/health/live"},
		{"POST", "/health/ready"},
		{"PUT", "/health/live"},
		{"DELETE", "/health/ready"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != 405 {
			t.Errorf("%s %s: %d, muốn 405", tc.method, tc.path, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s %s: Allow = %q, muốn %q", tc.method, tc.path, allow, "GET, HEAD")
		}
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, p := range []string{"/health/live", "/health/ready"} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
			if rec.Code != 200 {
				t.Errorf("%s %s: %d, muốn 200", method, p, rec.Code)
			}
		}
	}
}

func TestCheckHealth(t *testing.T) {
	ok := httptest.NewServer(Health(nil))
	if err := CheckHealth(context.Background(), ok.URL+"/health/ready"); err != nil {
		t.Fatalf("server khỏe: %v", err)
	}
	if err := CheckHealth(context.Background(), ok.URL+"/khong-co"); err == nil {
		t.Fatal("404 phải lỗi")
	}
	bad := httptest.NewServer(Health(func(context.Context) error { return errors.New("down") }))
	defer bad.Close()
	if err := CheckHealth(context.Background(), bad.URL+"/health/ready"); err == nil {
		t.Fatal("503 phải lỗi")
	}
	ok.Close()
	if err := CheckHealth(context.Background(), ok.URL+"/health/ready"); err == nil {
		t.Fatal("server đã dừng phải lỗi")
	}
}
