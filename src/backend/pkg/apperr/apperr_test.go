package apperr_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"minibox/pkg/apperr"
)

func TestAsThroughWrapping(t *testing.T) {
	orig := apperr.New(apperr.NotFound, "order_not_found", "không có đơn")
	err := fmt.Errorf("lớp 3: %w", fmt.Errorf("lớp 2: %w", errors.Join(errors.New("khác"), fmt.Errorf("lớp 1: %w", orig))))

	var got *apperr.Error
	if !errors.As(err, &got) {
		t.Fatal("errors.As không lấy được *Error")
	}
	if got != orig || got.Kind != apperr.NotFound || got.Code != "order_not_found" || got.Detail != "không có đơn" {
		t.Fatalf("got %+v", got)
	}
}

func TestErrorString(t *testing.T) {
	e := apperr.New(apperr.Conflict, "dup", "trùng")
	if e.Error() != "dup: trùng" {
		t.Fatalf("Error() = %q", e.Error())
	}
	if apperr.New(apperr.Gone, "gone", "").Error() != "gone" {
		t.Fatal("detail rỗng phải chỉ trả code")
	}
}

func TestIsByCode(t *testing.T) {
	base := apperr.New(apperr.TooManyRequests, "too_many_attempts", "thử lại sau")
	sameCodeOtherWait := &apperr.Error{Code: "too_many_attempts", Kind: apperr.TooManyRequests, Detail: "khác", RetryAfter: 90 * time.Second}
	otherCode := apperr.New(apperr.Unauthorized, "session_expired", "hết phiên")

	if !errors.Is(sameCodeOtherWait, base) {
		t.Fatal("cùng Code nhưng khác RetryAfter/Detail phải errors.Is đúng")
	}
	if !errors.Is(base, base) {
		t.Fatal("cùng instance phải errors.Is đúng")
	}
	// Bọc %w vẫn match theo Code.
	wrapped := fmt.Errorf("lớp ngoài: %w", sameCodeOtherWait)
	if !errors.Is(wrapped, base) {
		t.Fatal("bọc %w quanh lỗi cùng Code phải errors.Is đúng")
	}
	if errors.Is(otherCode, base) || errors.Is(base, otherCode) {
		t.Fatal("khác Code phải errors.Is sai")
	}
	if errors.Is(base, errors.New("too_many_attempts")) {
		t.Fatal("target không phải *apperr.Error phải errors.Is sai")
	}
	if errors.Is(errors.New("x"), base) {
		t.Fatal("lỗi thường so với target *apperr.Error phải sai")
	}
}

func TestErrorRetryAfterField(t *testing.T) {
	e := &apperr.Error{Code: "too_many_attempts", Kind: apperr.TooManyRequests, RetryAfter: 61 * time.Second}
	if e.RetryAfter != 61*time.Second || e.Kind != apperr.TooManyRequests {
		t.Fatalf("got %+v", e)
	}
	if apperr.StepUpRequired == apperr.TooManyRequests || apperr.StepUpRequired <= apperr.Unavailable {
		t.Fatal("Kind mới phải nằm sau Unavailable và khác nhau")
	}
}
