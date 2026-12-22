package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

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
		{"vi phạm khác", &pgconn.PgError{Code: "23514"}, nil},
		{"lỗi khác", other, other},
		{"không lỗi", nil, nil},
	}
	for _, c := range cases {
		got := mapErr(c.in)
		switch {
		case c.want == nil && c.name == "vi phạm khác":
			if got != error(c.in) {
				t.Errorf("%s: mapErr = %v, muốn giữ nguyên", c.name, got)
			}
		case got != c.want:
			t.Errorf("%s: mapErr = %v, muốn %v", c.name, got, c.want)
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

func TestHashConversion(t *testing.T) {
	h := []byte{0x00, 0xab, 0xff}
	if s := hashStr(h); s != "00abff" {
		t.Errorf("hashStr = %q", s)
	}
	if got := hashBytes(hashStr(h)); string(got) != string(h) {
		t.Errorf("hashBytes = %x", got)
	}
}

func TestTimeConversion(t *testing.T) {
	now := time.Date(2026, 12, 22, 7, 0, 0, 0, time.FixedZone("x", 7*3600))
	if v := ts(now); !v.Valid || !v.Time.Equal(now) {
		t.Errorf("ts = %+v", v)
	}
	if v := tsPtr(nil); v.Valid {
		t.Errorf("tsPtr(nil) = %+v, muốn NULL", v)
	}
	if v := tsPtr(&now); !v.Valid || !v.Time.Equal(now) {
		t.Errorf("tsPtr = %+v", v)
	}
	if timePtr(pgtype.Timestamptz{}) != nil {
		t.Error("timePtr(NULL) phải là nil")
	}
	got := timePtr(ts(now))
	if got == nil || !got.Equal(now) || got.Location() != time.UTC {
		t.Errorf("timePtr = %v, muốn cùng thời điểm ở UTC", got)
	}
	if u := utc(ts(now)); u.Location() != time.UTC || !u.Equal(now) {
		t.Errorf("utc = %v", u)
	}
}

func TestTextPtr(t *testing.T) {
	if textPtr(nil).Valid {
		t.Error("textPtr(nil) phải là NULL")
	}
	s := "abc"
	if v := textPtr(&s); !v.Valid || v.String != s {
		t.Errorf("textPtr = %+v", v)
	}
}

func TestNewIDIsUnique(t *testing.T) {
	if newID() == newID() {
		t.Error("newID trả trùng")
	}
}
