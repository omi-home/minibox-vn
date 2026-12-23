package store_test

import (
	"bytes"
	"testing"

	"uuid"

	"minibox/services/identity/internal/store"
)

func mustSecretCipher(t *testing.T, key []byte) *store.SecretCipher {
	t.Helper()
	c, err := store.NewSecretCipher(key)
	if err != nil {
		t.Fatalf("NewSecretCipher(%d byte) lỗi: %v", len(key), err)
	}
	return c
}

// TestSecretCipherRoundTrip bắt lỗi Seal/Open không khôi phục đúng bản gốc.
func TestSecretCipherRoundTrip(t *testing.T) {
	c := mustSecretCipher(t, bytes.Repeat([]byte{1}, 32))
	accountID := uuid.NewV7()
	plain := []byte("secret TOTP 20 byte mẫu")

	sealed := c.Seal(plain, accountID)
	if bytes.Contains(sealed, plain) {
		t.Fatal("bản đã mã hóa không được chứa bản gốc")
	}
	got, err := c.Open(sealed, accountID)
	if err != nil {
		t.Fatalf("Open lỗi: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, want %q", got, plain)
	}
}

// TestSecretCipherSealsDiffer bắt lỗi nonce cố định: hai lần Seal cùng bản gốc phải khác nhau.
func TestSecretCipherSealsDiffer(t *testing.T) {
	c := mustSecretCipher(t, bytes.Repeat([]byte{2}, 32))
	accountID := uuid.NewV7()
	plain := []byte("secret TOTP 20 byte mẫu")

	a := c.Seal(plain, accountID)
	b := c.Seal(plain, accountID)
	if bytes.Equal(a, b) {
		t.Fatal("hai lần Seal giống hệt nhau, nonce phải ngẫu nhiên")
	}
	for _, sealed := range [][]byte{a, b} {
		got, err := c.Open(sealed, accountID)
		if err != nil {
			t.Fatalf("Open lỗi: %v", err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("Open = %q, want %q", got, plain)
		}
	}
}

// TestSecretCipherTamperedAndWrongAccount bắt lỗi Open chấp nhận bản bị sửa một byte
// hoặc mở bằng accountID khác (AAD sai).
func TestSecretCipherTamperedAndWrongAccount(t *testing.T) {
	c := mustSecretCipher(t, bytes.Repeat([]byte{3}, 32))
	accountID := uuid.NewV7()
	sealed := c.Seal([]byte("secret TOTP 20 byte mẫu"), accountID)

	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 1
	if _, err := c.Open(tampered, accountID); err == nil {
		t.Fatal("Open bản bị sửa một byte phải trả lỗi")
	}
	if _, err := c.Open(sealed, uuid.NewV7()); err == nil {
		t.Fatal("Open bằng accountID khác phải trả lỗi")
	}
	if _, err := c.Open(sealed[:1], accountID); err == nil {
		t.Fatal("Open bản mã hóa quá ngắn phải trả lỗi")
	}
}

// TestSecretCipherKeySize bắt lỗi NewSecretCipher chấp nhận khóa khác 32 byte.
func TestSecretCipherKeySize(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := store.NewSecretCipher(make([]byte, n)); err == nil {
			t.Errorf("NewSecretCipher(%d byte) phải trả lỗi", n)
		}
	}
	if _, err := store.NewSecretCipher(make([]byte, 32)); err != nil {
		t.Errorf("NewSecretCipher(32 byte) lỗi: %v", err)
	}
}
