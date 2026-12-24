package httpx

import (
	"encoding/json"
	"errors"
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

func TestWriteProblemUnknownKindHidesDetail(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteProblem(rec, httptest.NewRequest("GET", "/", nil), apperr.New(apperr.Kind(99), "leaky_code", "chi tiết nội bộ"))
	var p map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 500 || p["code"] != "internal_error" || p["detail"] != nil || strings.Contains(rec.Body.String(), "leaky") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestWriteProblemStepUpKeepsCode(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteProblem(rec, httptest.NewRequest("GET", "/", nil), apperr.New(apperr.StepUpRequired, "step_up_required", "cần xác thực lại"))
	var p map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 401 || p["code"] != "step_up_required" || p["type"] != "urn:minibox:error:step_up_required" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestWriteProblemRetryAfter(t *testing.T) {
	cases := map[string]struct {
		retry time.Duration
		want  string
	}{
		"whole seconds":  {61 * time.Second, "61"},
		"rounds up":      {61*time.Second + 300*time.Millisecond, "62"},
		"sub-second":     {200 * time.Millisecond, "1"},
		"none when zero": {0, ""},
	}
	for name, c := range cases {
		rec := httptest.NewRecorder()
		err := &apperr.Error{Code: "too_many_attempts", Kind: apperr.TooManyRequests, Detail: "thử lại sau", RetryAfter: c.retry}
		WriteProblem(rec, httptest.NewRequest("GET", "/", nil), err)
		if rec.Code != 429 {
			t.Errorf("%s: status %d, want 429", name, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != c.want {
			t.Errorf("%s: Retry-After %q, want %q", name, got, c.want)
		}
	}
}

func TestWriteProblemUnknownKindRetryAfterHidden(t *testing.T) {
	rec := httptest.NewRecorder()
	err := &apperr.Error{Code: "too_many_attempts", Kind: apperr.Kind(99), Detail: "chi tiết nội bộ", RetryAfter: 61 * time.Second}
	WriteProblem(rec, httptest.NewRequest("GET", "/", nil), err)
	if rec.Code != 500 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, ok := rec.Header()["Retry-After"]; ok {
		t.Fatal("Kind lạ phải thành 500 không có header Retry-After")
	}
}

func TestWriteProblemNoRetryAfterForOtherErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteProblem(rec, httptest.NewRequest("GET", "/", nil), apperr.New(apperr.Conflict, "dup", "trùng"))
	if _, ok := rec.Header()["Retry-After"]; ok {
		t.Fatal("lỗi khác không được có Retry-After")
	}
}
