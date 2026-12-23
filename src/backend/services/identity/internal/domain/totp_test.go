package domain

import (
	"bytes"
	"testing"
	"time"
)

var rfcSecret = []byte("12345678901234567890")

func TestTOTPCodeRFC6238Vectors(t *testing.T) {
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804"} {
		if got := TOTPCode(rfcSecret, unix/30); got != want {
			t.Errorf("TOTPCode(T=%d) = %q, want %q", unix, got, want)
		}
	}
}

func TestMatchTOTPWindow(t *testing.T) {
	now := time.Unix(1111111109, 0)
	current := now.Unix() / 30
	for offset, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		step, ok := MatchTOTP(rfcSecret, TOTPCode(rfcSecret, current+offset), now, nil)
		if ok != want {
			t.Errorf("offset %d: ok = %v, want %v", offset, ok, want)
		}
		if ok && step != current+offset {
			t.Errorf("offset %d: step = %d, want %d", offset, step, current+offset)
		}
	}
}

func TestMatchTOTPRejectsUsedStep(t *testing.T) {
	now := time.Unix(1111111109, 0)
	current := now.Unix() / 30
	for offset, want := range map[int64]bool{-1: false, 0: false, 1: true} {
		last := current
		if _, ok := MatchTOTP(rfcSecret, TOTPCode(rfcSecret, current+offset), now, &last); ok != want {
			t.Errorf("offset %d: ok = %v, want %v", offset, ok, want)
		}
	}
}

func TestMatchTOTPRejectsMalformedCode(t *testing.T) {
	for _, code := range []string{"", "81804", "0818040", "abcdef"} {
		if _, ok := MatchTOTP(rfcSecret, code, time.Unix(1111111109, 0), nil); ok {
			t.Errorf("MatchTOTP(%q) accepted", code)
		}
	}
}

func TestNewTOTPSecret(t *testing.T) {
	first, second := NewTOTPSecret(), NewTOTPSecret()
	if len(first) != 20 || len(second) != 20 {
		t.Fatalf("lengths = %d, %d, want 20", len(first), len(second))
	}
	if bytes.Equal(first, second) {
		t.Fatal("two secrets are equal")
	}
}

func TestTOTPURI(t *testing.T) {
	// 16 byte cho Base32 có đệm nếu không tắt, nên bắt được lỗi còn dấu '='.
	cases := []struct {
		secret []byte
		email  string
		want   string
	}{
		{rfcSecret, "an@example.com", "otpauth://totp/Minibox:an@example.com?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Minibox"},
		{rfcSecret[:16], "a?b#c@example.com", "otpauth://totp/Minibox:a%3Fb%23c@example.com?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY&issuer=Minibox"},
	}
	for _, c := range cases {
		if got := TOTPURI(c.secret, c.email); got != c.want {
			t.Errorf("TOTPURI = %q, want %q", got, c.want)
		}
	}
}
