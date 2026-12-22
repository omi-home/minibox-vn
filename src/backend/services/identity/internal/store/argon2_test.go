package store

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

// TestArgon2HashFormat bắt lỗi định dạng PHC lệch: tiền tố, tham số, độ dài muối và khóa.
func TestArgon2HashFormat(t *testing.T) {
	h := NewArgon2Hasher()
	hash, err := h.Hash("mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lỗi: %v", err)
	}
	const prefix = "$argon2id$v=19$m=19456,t=2,p=1$"
	if !strings.HasPrefix(hash, prefix) {
		t.Fatalf("hash = %q, phải bắt đầu %q", hash, prefix)
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		t.Fatalf("hash có %d trường, cần 6: %q", len(parts), hash)
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("muối không giải được base64: %v", err)
	}
	if len(salt) != 16 {
		t.Fatalf("muối dài %d byte, cần 16", len(salt))
	}
	key, err := base64.RawURLEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("khóa không giải được base64: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("khóa dài %d byte, cần 32", len(key))
	}
}

// TestArgon2HashSaltsDiffer bắt lỗi muối cố định: hai lần băm cùng mật khẩu phải khác nhau.
func TestArgon2HashSaltsDiffer(t *testing.T) {
	h := NewArgon2Hasher()
	a, err := h.Hash("mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lần một lỗi: %v", err)
	}
	b, err := h.Hash("mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lần hai lỗi: %v", err)
	}
	if a == b {
		t.Fatalf("hai lần băm giống hệt nhau: %q", a)
	}
}

// TestArgon2VerifyCorrect bắt lỗi Verify từ chối mật khẩu đúng.
func TestArgon2VerifyCorrect(t *testing.T) {
	h := NewArgon2Hasher()
	hash, err := h.Hash("mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lỗi: %v", err)
	}
	ok, needsRehash, err := h.Verify(hash, "mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Verify lỗi: %v", err)
	}
	if !ok {
		t.Fatal("Verify mật khẩu đúng phải trả ok")
	}
	if needsRehash {
		t.Fatal("hash dùng tham số hiện hành không được báo needsRehash")
	}
}

// TestArgon2VerifyWrongPassword bắt lỗi Verify chấp nhận mật khẩu sai.
func TestArgon2VerifyWrongPassword(t *testing.T) {
	h := NewArgon2Hasher()
	hash, err := h.Hash("mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lỗi: %v", err)
	}
	ok, _, err := h.Verify(hash, "mật khẩu sai hoàn toàn")
	if err != nil {
		t.Fatalf("Verify mật khẩu sai không được trả lỗi: %v", err)
	}
	if ok {
		t.Fatal("Verify mật khẩu sai phải trả !ok")
	}
}

// TestArgon2VerifyLegacyParamsNeedsRehash bắt lỗi Verify không báo khi tham số đã cũ.
// Hash dựng tay bằng argon2.IDKey với tham số cũ, độc lập với code đang test.
func TestArgon2VerifyLegacyParamsNeedsRehash(t *testing.T) {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte("mật khẩu đủ mạnh 123"), salt, 1, 4096, 1, 32)
	stored := "$argon2id$v=19$m=4096,t=1,p=1$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" +
		base64.RawURLEncoding.EncodeToString(key)

	h := NewArgon2Hasher()
	ok, needsRehash, err := h.Verify(stored, "mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Verify hash tham số cũ lỗi: %v", err)
	}
	if !ok {
		t.Fatal("Verify mật khẩu đúng với hash tham số cũ phải trả ok")
	}
	if !needsRehash {
		t.Fatal("hash tham số cũ phải báo needsRehash")
	}
}

// TestArgon2VerifyMalformed bắt lỗi Verify panic hoặc chấp nhận chuỗi hỏng.
func TestArgon2VerifyMalformed(t *testing.T) {
	salt := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	shortSalt := base64.RawURLEncoding.EncodeToString([]byte("ngan"))
	shortKey := base64.RawURLEncoding.EncodeToString(make([]byte, 8))
	valid := "$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$" + key

	cases := map[string]string{
		"rỗng":             "",
		"không phải PHC":   "khong-phai-hash",
		"thiếu trường":     "$argon2id$v=19$m=19456,t=2,p=1$",
		"thừa trường":      valid + "$extra",
		"sai thuật toán":   strings.Replace(valid, "argon2id", "argon2i", 1),
		"sai phiên bản":    strings.Replace(valid, "v=19", "v=16", 1),
		"thiếu t":          "$argon2id$v=19$m=19456,p=1$" + salt + "$" + key,
		"tham số không số": "$argon2id$v=19$m=abc,t=2,p=1$" + salt + "$" + key,
		"bộ nhớ bằng 0":    "$argon2id$v=19$m=0,t=2,p=1$" + salt + "$" + key,
		"thời gian bằng 0": "$argon2id$v=19$m=19456,t=0,p=1$" + salt + "$" + key,
		"luồng bằng 0":     "$argon2id$v=19$m=19456,t=2,p=0$" + salt + "$" + key,
		"muối hỏng base64": "$argon2id$v=19$m=19456,t=2,p=1$!!!$" + key,
		"muối quá ngắn":    "$argon2id$v=19$m=19456,t=2,p=1$" + shortSalt + "$" + key,
		"khóa quá ngắn":    "$argon2id$v=19$m=19456,t=2,p=1$" + salt + "$" + shortKey,
	}
	h := NewArgon2Hasher()
	for name, stored := range cases {
		ok, _, err := h.Verify(stored, "mật khẩu đủ mạnh 123")
		if err == nil {
			t.Errorf("%s: Verify(%q) phải trả lỗi", name, stored)
		}
		if ok {
			t.Errorf("%s: Verify(%q) không được trả ok", name, stored)
		}
	}
}

// TestArgon2VerifyHugeMemoryRejected bắt lỗi Verify cấp bộ nhớ theo m trong hash khi quá 64 MiB.
func TestArgon2VerifyHugeMemoryRejected(t *testing.T) {
	salt := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, m := range []string{"65537", "1048576"} {
		stored := "$argon2id$v=19$m=" + m + ",t=2,p=1$" + salt + "$" + key
		ok, _, err := NewArgon2Hasher().Verify(stored, "mật khẩu đủ mạnh 123")
		if err == nil {
			t.Errorf("m=%s: Verify phải trả lỗi khi đòi quá 64 MiB bộ nhớ", m)
		}
		if ok {
			t.Errorf("m=%s: Verify không được trả ok", m)
		}
	}
}

// TestArgon2SemaphoreCapacity bắt lỗi số lần băm đồng thời lệch runtime.NumCPU().
func TestArgon2SemaphoreCapacity(t *testing.T) {
	h := NewArgon2Hasher()
	n := int64(runtime.NumCPU())
	for i := int64(0); i < n; i++ {
		if !h.sem.TryAcquire(1) {
			t.Fatalf("TryAcquire lần %d phải được", i+1)
		}
	}
	if h.sem.TryAcquire(1) {
		t.Fatalf("lần băm đồng thời phải giới hạn ở NumCPU=%d", n)
	}
	for i := int64(0); i < n; i++ {
		h.sem.Release(1)
	}
	if !h.sem.TryAcquire(1) {
		t.Fatal("sau khi trả slot phải băm tiếp được")
	}
	h.sem.Release(1)
}
