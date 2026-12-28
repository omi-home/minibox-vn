package domain_test

import (
	"bytes"
	"regexp"
	"testing"

	"minibox/services/identity/internal/domain"
)

var recoveryFormat = regexp.MustCompile(`^[2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{4}$`)

func TestRecoveryCodesDistinctAndFormatted(t *testing.T) {
	plain, hashes := domain.NewRecoveryCodes()
	if len(plain) != 10 || len(hashes) != 10 {
		t.Fatalf("len = %d, %d; muốn 10", len(plain), len(hashes))
	}
	seen := map[string]bool{}
	for _, c := range plain {
		if !recoveryFormat.MatchString(c) {
			t.Fatalf("mã %q sai định dạng", c)
		}
		if seen[c] {
			t.Fatalf("mã %q trùng", c)
		}
		seen[c] = true
	}
}

func TestRecoveryCodesHashMatchesNormalized(t *testing.T) {
	plain, hashes := domain.NewRecoveryCodes()
	for i, c := range plain {
		norm, ok := domain.NormalizeRecoveryCode(c)
		if !ok || norm != c {
			t.Fatalf("NormalizeRecoveryCode(%q) = %q, %v", c, norm, ok)
		}
		if !bytes.Equal(hashes[i], domain.HashSecret(norm)) {
			t.Fatalf("băm của %q không khớp HashSecret", c)
		}
	}
}

func TestNormalizeRecoveryCode(t *testing.T) {
	for _, raw := range []string{" 7kq2m9xd ", "7KQ2-M9XD", "7kq2 m9xd", "7kq2-m9xd", "7KQ2\tM9XD", "7KQ2\u00a0M9XD", "7KQ2\u202fM9XD"} {
		got, ok := domain.NormalizeRecoveryCode(raw)
		if !ok || got != "7KQ2-M9XD" {
			t.Fatalf("NormalizeRecoveryCode(%q) = %q, %v; muốn 7KQ2-M9XD", raw, got, ok)
		}
	}
}

func TestNormalizeRecoveryCodeRejects(t *testing.T) {
	for _, raw := range []string{"", "123456", "7KQ2-M9X", "7KQ2-M9XDD", "0KQ2-M9XD", "1KQ2-M9XD", "IKQ2-M9XD", "OKQ2-M9XD", "7KQ2-M9X!"} {
		if got, ok := domain.NormalizeRecoveryCode(raw); ok {
			t.Fatalf("NormalizeRecoveryCode(%q) = %q, true; muốn false", raw, got)
		}
	}
}
