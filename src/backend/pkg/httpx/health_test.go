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
