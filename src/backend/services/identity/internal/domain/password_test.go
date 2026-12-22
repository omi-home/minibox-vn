package domain_test

import (
	"os"
	"strings"
	"testing"

	"minibox/services/identity/internal/domain"
)

func TestCheckPasswordTooShort(t *testing.T) {
	cases := []string{
		"",
		"123456789", // 9 rune
		strings.Repeat("a", 9),
		strings.Repeat("á", 9), // 9 rune có dấu
		strings.Repeat("😀", 9), // 9 rune emoji
	}
	for _, tc := range cases {
		err := domain.CheckPassword(tc)
		if err == nil {
			t.Fatalf("%q phải bị từ chối", tc)
		}
		if mustAppErr(t, err).Code != "password_too_short" {
			t.Fatalf("%q err = %v", tc, err)
		}
	}
}

func TestCheckPasswordAccepted(t *testing.T) {
	// 10 và 128 rune được nhận; chuỗi "a…a" nằm trong danh sách phổ biến nên dùng chuỗi khác.
	tenRunes := "aB3!xK9qZ2"
	cases := []string{
		strings.Repeat(tenRunes, 1),  // đúng 10 rune
		strings.Repeat(tenRunes, 12), // 120 rune
		strings.Repeat("á", 10),      // có dấu, đếm theo rune
		strings.Repeat("á", 128),     // đúng 128 rune có dấu
		"MậtKhẩuĐủDài123",            // 15 rune tiếng Việt có dấu
		"😀" + strings.Repeat("b", 9), // 10 rune, 13 byte
		strings.Repeat("😀", 10),
		strings.Repeat("😀", 128), // 128 rune = 512 byte, vẫn nhận
		"correcthorsebatterystaple",
	}
	for _, tc := range cases {
		if err := domain.CheckPassword(tc); err != nil {
			t.Fatalf("rune=%d %q bị từ chối oan: %v", len([]rune(tc)), tc, err)
		}
	}
}

func TestCheckPasswordTooLong(t *testing.T) {
	cases := []string{
		strings.Repeat("aB3!xK9qZ2", 13), // 130 rune
		strings.Repeat("á", 129),
		strings.Repeat("😀", 129),
	}
	for _, tc := range cases {
		err := domain.CheckPassword(tc)
		if err == nil {
			t.Fatalf("rune=%d phải bị từ chối", len([]rune(tc)))
		}
		if mustAppErr(t, err).Code != "password_too_long" {
			t.Fatalf("rune=%d err = %v", len([]rune(tc)), err)
		}
	}
}

func TestCheckPasswordCommon(t *testing.T) {
	cases := []string{
		"password123",
		"PASSWORD123",
		"Password123",
		"pAsSwOrD123",
		strings.Repeat("a", 10),
		strings.Repeat("A", 10),
	}
	for _, tc := range cases {
		err := domain.CheckPassword(tc)
		if err == nil {
			t.Fatalf("%q phải bị từ chối", tc)
		}
		if mustAppErr(t, err).Code != "password_too_common" {
			t.Fatalf("%q err = %v", tc, err)
		}
	}
}

func TestCommonPasswordsList(t *testing.T) {
	raw, err := os.ReadFile("common_passwords.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	count := 0
	for _, w := range strings.Split(string(raw), "\n") {
		w = strings.TrimRight(w, "\r")
		if w == "" || strings.HasPrefix(w, "#") {
			continue
		}
		count++
		if len([]rune(w)) < 10 {
			t.Fatalf("mật khẩu phổ biến %q ngắn hơn 10 ký tự", w)
		}
		lower := strings.ToLower(w)
		if seen[lower] {
			t.Fatalf("trùng (không phân biệt hoa thường): %q", w)
		}
		seen[lower] = true
	}
	if count < 1000 {
		t.Fatalf("danh sách chỉ có %d mật khẩu, cần ít nhất 1000", count)
	}
}
