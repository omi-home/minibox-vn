package apperr_test

import (
	"errors"
	"fmt"
	"testing"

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
