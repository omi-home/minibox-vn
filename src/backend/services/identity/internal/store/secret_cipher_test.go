package store_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

// TestSecretCipherDigest bắt lỗi Digest không khóa (chỉ SHA-256 của value,
// dò được khi lộ bảng vì mã khôi phục chỉ có 40 bit), không xác định theo
// (khóa, accountID, value), hoặc không cho ra 32 byte.
func TestSecretCipherDigest(t *testing.T) {
	key1 := bytes.Repeat([]byte{1}, 32)
	key2 := bytes.Repeat([]byte{2}, 32)
	c1 := mustSecretCipher(t, key1)
	c1Again := mustSecretCipher(t, key1)
	c2 := mustSecretCipher(t, key2)
	accountID := uuid.NewV7()
	otherAccountID := uuid.NewV7()
	value := []byte("7KQ2-M9XD-hash-32-byte")
	otherValue := []byte("khac-value-hash-32-byte")

	got := c1.Digest(value, accountID)
	if len(got) != 32 {
		t.Fatalf("Digest dài %d byte, want 32", len(got))
	}
	if again := c1Again.Digest(value, accountID); !bytes.Equal(got, again) {
		t.Fatalf("cùng khóa, value, accountID phải cho cùng kết quả: %x vs %x", got, again)
	}
	if other := c2.Digest(value, accountID); bytes.Equal(got, other) {
		t.Fatal("đổi khóa phải cho kết quả khác")
	}
	if other := c1.Digest(value, otherAccountID); bytes.Equal(got, other) {
		t.Fatal("đổi accountID phải cho kết quả khác")
	}
	if other := c1.Digest(otherValue, accountID); bytes.Equal(got, other) {
		t.Fatal("đổi value phải cho kết quả khác")
	}
	sum := sha256.Sum256(value)
	if bytes.Equal(got, sum[:]) {
		t.Fatal("Digest không được bằng SHA-256 của value (dò được khi lộ bảng)")
	}
}

// TestSecretCipherDigestKnownAnswer bắt lỗi đổi khóa con, info HKDF hoặc thứ tự
// ghi accountID nối value: khóa gốc 00 01 … 1f, accountID và value cố định phải
// cho đúng hex tính ngoài Digest (HKDF-SHA-256 không salt, info chứa recovery code).
func TestSecretCipherDigestKnownAnswer(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	c := mustSecretCipher(t, key)
	accountID := uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057")
	got := c.Digest([]byte("7KQ2-M9XD"), accountID)
	want, err := hex.DecodeString("d2b47d9e2ba64068e4188f86f41db1a49ad7f0a41bf44728e8253a1c1ad9cbec")
	if err != nil {
		t.Fatalf("hex mong đợi không hợp lệ: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Digest = %x, want %x", got, want)
	}
}
