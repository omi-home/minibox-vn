package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/pkg/apperr"
)

func TestMapErr(t *testing.T) {
	other := errors.New("lỗi khác")
	cases := []struct {
		name string
		in   error
		want error
	}{
		{"không có dòng", pgx.ErrNoRows, errNotFound},
		{"không có dòng bọc", fmt.Errorf("x: %w", pgx.ErrNoRows), errNotFound},
		{"vi phạm duy nhất", &pgconn.PgError{Code: "23505"}, errConflict},
		{"vi phạm khác giữ nguyên", &pgconn.PgError{Code: "23514"}, nil},
		{"lỗi khác", other, other},
		{"không lỗi", nil, nil},
	}
	for _, c := range cases {
		got := mapErr(c.in)
		want := c.want
		if want == nil {
			want = c.in
		}
		if !errors.Is(got, want) {
			t.Errorf("%s: mapErr = %v, muốn %v", c.name, got, want)
		}
	}
	var ae *apperr.Error
	if !errors.As(errConflict, &ae) || ae.Kind != apperr.Conflict || ae.Code != "conflict" {
		t.Errorf("errConflict = %v", errConflict)
	}
	if !errors.As(errNotFound, &ae) || ae.Kind != apperr.NotFound || ae.Code != "not_found" {
		t.Errorf("errNotFound = %v", errNotFound)
	}
}
