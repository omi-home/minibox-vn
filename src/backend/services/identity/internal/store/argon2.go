package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sync/semaphore"
)

// Tham số Argon2id hiện hành và giới hạn cho hash đã lưu.
const (
	argon2MemoryKiB  = 19456 // 19 MiB
	argon2Time       = 2
	argon2Threads    = 1
	argon2SaltLen    = 16
	argon2KeyLen     = 32
	argon2MaxMemory  = 64 << 10 // 64 MiB, tính theo KiB
	argon2MaxTime    = 16
	argon2MaxThreads = 16
	argon2PHCVersion = "v=19"
)

// ErrInvalidHash báo chuỗi băm không đúng định dạng PHC hoặc tham số ngoài giới hạn cho phép.
var ErrInvalidHash = errors.New("store: chuỗi băm mật khẩu không hợp lệ")

type argon2Params struct {
	memory  uint32
	time    uint32
	threads uint8
}

// Argon2Hasher băm mật khẩu bằng Argon2id.
type Argon2Hasher struct {
	sem *semaphore.Weighted
}

// NewArgon2Hasher tạo Argon2Hasher, giới hạn số lần băm đồng thời theo runtime.NumCPU().
func NewArgon2Hasher() *Argon2Hasher {
	return &Argon2Hasher{sem: semaphore.NewWeighted(int64(runtime.NumCPU()))}
}

// Hash băm mật khẩu bằng Argon2id với tham số hiện hành, trả chuỗi PHC.
// Chờ slot băm theo ctx; ctx hủy thì rời hàng đợi và trả lỗi của ctx.
func (h *Argon2Hasher) Hash(ctx context.Context, password string) (string, error) {
	if err := h.sem.Acquire(ctx, 1); err != nil {
		return "", fmt.Errorf("store: băm mật khẩu: %w", err)
	}
	defer h.sem.Release(1)

	salt := make([]byte, argon2SaltLen)
	rand.Read(salt) // từ Go 1.24 rand.Read không trả lỗi: lỗi hệ thống làm chương trình dừng hẳn.
	key := argon2.IDKey([]byte(password), salt, argon2Time, argon2MemoryKiB, argon2Threads, argon2KeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argon2MemoryKiB, argon2Time, argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify kiểm tra mật khẩu; needsRehash báo hash dùng tham số khác tham số hiện hành.
// Chuỗi hỏng hoặc tham số ngoài giới hạn (m quá 64 MiB, t hoặc p quá 16) trả ErrInvalidHash,
// không bao giờ panic. Chờ slot băm theo ctx; ctx hủy thì rời hàng đợi và trả lỗi của ctx.
func (h *Argon2Hasher) Verify(ctx context.Context, hash, password string) (ok, needsRehash bool, err error) {
	params, salt, key, err := parseArgon2Hash(hash)
	if err != nil {
		return false, false, err
	}

	if err := h.sem.Acquire(ctx, 1); err != nil {
		return false, false, fmt.Errorf("store: kiểm tra mật khẩu: %w", err)
	}
	defer h.sem.Release(1)

	candidate := argon2.IDKey([]byte(password), salt, params.time, params.memory, params.threads, uint32(len(key)))
	ok = subtle.ConstantTimeCompare(candidate, key) == 1
	current := params.memory == argon2MemoryKiB && params.time == argon2Time && params.threads == argon2Threads
	return ok, !current, nil
}

// parseArgon2Hash phân tích chuỗi PHC "$argon2id$v=19$m=…,t=…,p=…$muối$khóa".
func parseArgon2Hash(hash string) (argon2Params, []byte, []byte, error) {
	invalid := func(reason string) (argon2Params, []byte, []byte, error) {
		return argon2Params{}, nil, nil, fmt.Errorf("%w: %s", ErrInvalidHash, reason)
	}

	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" {
		return invalid("sai định dạng")
	}
	if parts[1] != "argon2id" {
		return invalid("sai thuật toán")
	}
	if parts[2] != argon2PHCVersion {
		return invalid("sai phiên bản")
	}

	params, err := parseArgon2Params(parts[3])
	if err != nil {
		return invalid("tham số hỏng")
	}

	// Từ chối trước khi phân bổ: m quá 64 MiB, hoặc t/p quá 16.
	if params.memory > argon2MaxMemory {
		return invalid("đòi quá 64 MiB bộ nhớ")
	}
	if params.time > argon2MaxTime || params.threads > argon2MaxThreads {
		return invalid("tham số vượt giới hạn cho phép")
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != argon2SaltLen {
		return invalid("muối hỏng")
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != argon2KeyLen {
		return invalid("khóa hỏng")
	}
	return params, salt, key, nil
}

// parseArgon2Params phân tích "m=…,t=…,p=…" thành tham số; mọi giá trị phải khác 0.
func parseArgon2Params(s string) (argon2Params, error) {
	var p argon2Params
	seen := make(map[string]bool, 3)
	for _, field := range strings.Split(s, ",") {
		name, value, found := strings.Cut(field, "=")
		if !found || seen[name] {
			return p, fmt.Errorf("tham số hỏng: %q", field)
		}
		seen[name] = true
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil || n == 0 {
			return p, fmt.Errorf("tham số hỏng: %q", field)
		}
		switch name {
		case "m":
			p.memory = uint32(n)
		case "t":
			p.time = uint32(n)
		case "p":
			if n > 255 {
				return p, fmt.Errorf("tham số hỏng: %q", field)
			}
			p.threads = uint8(n)
		default:
			return p, fmt.Errorf("tham số hỏng: %q", field)
		}
	}
	if len(seen) != 3 {
		return p, errors.New("thiếu tham số")
	}
	return p, nil
}
