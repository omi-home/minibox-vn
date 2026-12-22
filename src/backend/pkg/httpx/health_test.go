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
