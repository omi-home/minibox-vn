package store

import (
	"context"
	"encoding/base64"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestArgon2HashFormat bắt lỗi định dạng PHC lệch: tiền tố, tham số, độ dài muối và khóa,
// và mã hóa base64 không đúng chuẩn PHC (RawStdEncoding, không chứa '-' hay '_').
func TestArgon2HashFormat(t *testing.T) {
	h := NewArgon2Hasher()
	hash, err := h.Hash(context.Background(), "mật khẩu đủ mạnh 123")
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
	if strings.ContainsAny(parts[4]+parts[5], "-_=") {
		t.Fatalf("PHC dùng base64 chuẩn không đệm, không được chứa - _ =: %q", hash)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("muối không giải được bằng RawStdEncoding: %v", err)
	}
	if len(salt) != 16 {
		t.Fatalf("muối dài %d byte, cần 16", len(salt))
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("khóa không giải được bằng RawStdEncoding: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("khóa dài %d byte, cần 32", len(key))
	}
}

// TestArgon2VerifyFixture bắt lỗi Verify không đọc được hash do công cụ khác tạo.
// Fixture độc lập (RFC 9106, Argon2id v=19): password "password", muối 0x00..0x0f,
// t=3, m=65536 KiB (đúng 64 MiB), p=4, khóa 32 byte bd4ace85…20fd58.
// Khóa chứa '+' và '/' nên chỉ giải được bằng RawStdEncoding, không phải URL encoding.
func TestArgon2VerifyFixture(t *testing.T) {
	const stored = "$argon2id$v=19$m=65536,t=3,p=4$AAECAwQFBgcICQoLDA0ODw$vUrOhcKV+zjYROFncankOSUoKsmCyGVr5Vou9s8g/Vg"
	h := NewArgon2Hasher()

	ok, needsRehash, err := h.Verify(context.Background(), stored, "password")
	if err != nil {
		t.Fatalf("Verify fixture lỗi: %v", err)
	}
	if !ok {
		t.Fatal("Verify fixture phải trả ok với mật khẩu đúng")
	}
	if !needsRehash {
		t.Fatal("fixture tham số khác hiện hành phải báo needsRehash")
	}

	ok, _, err = h.Verify(context.Background(), stored, "sai mật khẩu")
	if err != nil {
		t.Fatalf("Verify fixture mật khẩu sai lỗi: %v", err)
	}
	if ok {
		t.Fatal("Verify fixture mật khẩu sai không được trả ok")
	}
}

// TestArgon2HashSaltsDiffer bắt lỗi muối cố định: hai lần băm cùng mật khẩu phải khác nhau.
func TestArgon2HashSaltsDiffer(t *testing.T) {
	h := NewArgon2Hasher()
	a, err := h.Hash(context.Background(), "mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lần một lỗi: %v", err)
	}
	b, err := h.Hash(context.Background(), "mật khẩu đủ mạnh 123")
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
	hash, err := h.Hash(context.Background(), "mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lỗi: %v", err)
	}
	ok, needsRehash, err := h.Verify(context.Background(), hash, "mật khẩu đủ mạnh 123")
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
	hash, err := h.Hash(context.Background(), "mật khẩu đủ mạnh 123")
	if err != nil {
		t.Fatalf("Hash lỗi: %v", err)
	}
	ok, _, err := h.Verify(context.Background(), hash, "mật khẩu sai hoàn toàn")
	if err != nil {
		t.Fatalf("Verify mật khẩu sai không được trả lỗi: %v", err)
	}
	if ok {
		t.Fatal("Verify mật khẩu sai phải trả !ok")
	}
}

// TestArgon2VerifyLegacyParamsNeedsRehash bắt lỗi Verify không báo khi tham số đã cũ.
// Hash dựng tay với tham số cũ (m=4096,t=1,p=1), muối "0123456789abcdef",
// khóa độc lập tính sẵn bằng RawStdEncoding.
func TestArgon2VerifyLegacyParamsNeedsRehash(t *testing.T) {
	const stored = "$argon2id$v=19$m=4096,t=1,p=1$MDEyMzQ1Njc4OWFiY2RlZg$P5dba5aNu5buGlIU4TfVdDTx2DGbBZjucuUvmcr0bO0"

	h := NewArgon2Hasher()
	ok, needsRehash, err := h.Verify(context.Background(), stored, "mat khau dung manh 123")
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
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	shortSalt := base64.RawStdEncoding.EncodeToString([]byte("ngan"))
	shortKey := base64.RawStdEncoding.EncodeToString(make([]byte, 8))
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
		"muối URL-safe":    "$argon2id$v=19$m=19456,t=2,p=1$" + base64.RawURLEncoding.EncodeToString([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}) + "$" + key,
	}
	h := NewArgon2Hasher()
	for name, stored := range cases {
		ok, _, err := h.Verify(context.Background(), stored, "mật khẩu đủ mạnh 123")
		if err == nil {
			t.Errorf("%s: Verify(%q) phải trả lỗi", name, stored)
		}
		if ok {
			t.Errorf("%s: Verify(%q) không được trả ok", name, stored)
		}
	}
}

// TestArgon2VerifyExcessiveParamsRejected bắt lỗi Verify chạy với t hoặc p quá lớn trong hash.
func TestArgon2VerifyExcessiveParamsRejected(t *testing.T) {
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct{ name, stored string }{
		{"t=17", "$argon2id$v=19$m=19456,t=17,p=1$" + salt + "$" + key},
		{"t rất lớn", "$argon2id$v=19$m=19456,t=4294967295,p=1$" + salt + "$" + key},
		{"p=17", "$argon2id$v=19$m=19456,t=2,p=17$" + salt + "$" + key},
		{"p=255", "$argon2id$v=19$m=19456,t=2,p=255$" + salt + "$" + key},
	} {
		ok, _, err := NewArgon2Hasher().Verify(context.Background(), tc.stored, "mật khẩu đủ mạnh 123")
		if err == nil {
			t.Errorf("%s: Verify phải trả lỗi", tc.name)
		}
		if ok {
			t.Errorf("%s: Verify không được trả ok", tc.name)
		}
	}
}

// TestArgon2VerifyHugeMemoryRejected bắt lỗi Verify cấp bộ nhớ theo m trong hash khi quá 64 MiB.
func TestArgon2VerifyHugeMemoryRejected(t *testing.T) {
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	for _, m := range []string{"65537", "1048576"} {
		stored := "$argon2id$v=19$m=" + m + ",t=2,p=1$" + salt + "$" + key
		ok, _, err := NewArgon2Hasher().Verify(context.Background(), stored, "mật khẩu đủ mạnh 123")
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

// TestArgon2CancelledContextLeavesQueue bắt lỗi Hash/Verify chờ semaphore vô hạn
// khi ctx đã hủy: phải trả lỗi của ctx ngay, không chiếm slot, không băm.
func TestArgon2CancelledContextLeavesQueue(t *testing.T) {
	h := NewArgon2Hasher()
	n := int64(runtime.NumCPU())
	for i := int64(0); i < n; i++ {
		if !h.sem.TryAcquire(1) {
			t.Fatalf("TryAcquire lần %d phải được", i+1)
		}
	}
	defer func() {
		for i := int64(0); i < n; i++ {
			h.sem.Release(1)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // hủy trước khi gọi: semaphore đầy nên phải trả context.Canceled.

	done := make(chan error, 1)
	go func() {
		_, err := h.Hash(ctx, "mật khẩu đủ mạnh 123")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Hash với ctx đã hủy phải trả context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Hash với ctx đã hủy treo quá 5 giây")
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	valid, err := func() (string, error) {
		// Tạo hash hợp lệ bằng hasher riêng để Verify dùng; semaphore của h đang đầy.
		return NewArgon2Hasher().Hash(context.Background(), "mật khẩu đủ mạnh 123")
	}()
	if err != nil {
		t.Fatalf("tạo hash mẫu lỗi: %v", err)
	}
	done2 := make(chan error, 1)
	go func() {
		_, _, err := h.Verify(ctx2, valid, "mật khẩu đủ mạnh 123")
		done2 <- err
	}()
	select {
	case err := <-done2:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Verify với ctx đã hủy phải trả context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Verify với ctx đã hủy treo quá 5 giây")
	}
}
