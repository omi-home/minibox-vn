package domain_test

import (
	"errors"
	"strings"
	"testing"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
)

func mustAppErr(t *testing.T, err error) *apperr.Error {
	t.Helper()
	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("lỗi %v (%T) không phải *apperr.Error", err, err)
	}
	return appErr
}

func TestNormalizeEmailTrimLower(t *testing.T) {
	got, err := domain.NormalizeEmail(" Chu@Minibox.VN ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "chu@minibox.vn" {
		t.Fatalf("got %q", got)
	}
}

func TestNormalizeEmailMissingAt(t *testing.T) {
	_, err := domain.NormalizeEmail("chu")
	if mustAppErr(t, err).Code != "email_invalid" {
		t.Fatalf("err = %v", err)
	}
}

func TestNormalizeEmailInvalid(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"@minibox.vn",
		"chu@",
		"chu@minibox",
		"chu@@minibox.vn",
		"a b@minibox.vn",
		"chu@ minibox.vn",
		"chu@minibox..vn",
		"chu@.minibox.vn",
		"chu@minibox.vn.",
		".chu@minibox.vn",
		"chu.@minibox.vn",
		strings.Repeat("a", 65) + "@minibox.vn",
		strings.Repeat("a", 60) + "@" + strings.Repeat("a", 200) + ".vn",
		"chu@minibox_vn.vn",
		"chu@[127.0.0.1]",
		"chu@a-.vn",
		"chu@sub.-minibox.vn",
		"chu@" + strings.Repeat("a", 64) + ".vn",
	}
	for _, tc := range cases {
		_, err := domain.NormalizeEmail(tc)
		if err == nil {
			t.Fatalf("%q phải bị từ chối", tc)
		}
		if mustAppErr(t, err).Code != "email_invalid" {
			t.Fatalf("%q err = %v", tc, err)
		}
	}
}

func TestNormalizeEmailValid(t *testing.T) {
	cases := map[string]string{
		"chu@minibox.vn":                     "chu@minibox.vn",
		"CHU@Minibox.VN":                     "chu@minibox.vn",
		"\tChu@Minibox.VN\n":                 "chu@minibox.vn",
		"chu.nguyen+tag@minibox.vn":          "chu.nguyen+tag@minibox.vn",
		"chu_nguyen@minibox.vn":              "chu_nguyen@minibox.vn",
		"chu-nguyen@minibox.vn":              "chu-nguyen@minibox.vn",
		"o'hara@minibox.vn":                  "o'hara@minibox.vn",
		"chu@sub.minibox.vn":                 "chu@sub.minibox.vn",
		"user!#$%&'*+-/=?^_`{|}~@minibox.vn": "user!#$%&'*+-/=?^_`{|}~@minibox.vn",
	}
	for in, want := range cases {
		got, err := domain.NormalizeEmail(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
}
