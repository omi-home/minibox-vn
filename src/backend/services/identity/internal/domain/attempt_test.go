package domain_test

import (
	"errors"
	"testing"
	"time"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
)

func TestLockDurationAccountThreshold(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0},
		{1, 0},
		{4, 0},
		{5, time.Minute},
		{6, 2 * time.Minute},
		{7, 4 * time.Minute},
		{8, 8 * time.Minute},
		{9, 15 * time.Minute},
		{10, 15 * time.Minute},
		{100, 15 * time.Minute},
	}
	for _, c := range cases {
		if got := domain.LockDuration(c.failures, domain.AccountThreshold); got != c.want {
			t.Errorf("LockDuration(%d, 5) = %v, want %v", c.failures, got, c.want)
		}
	}
}

func TestLockDurationAddressThreshold(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0},
		{48, 0},
		{49, 0},
		{50, time.Minute},
		{51, 2 * time.Minute},
		{52, 4 * time.Minute},
		{53, 8 * time.Minute},
		{54, 15 * time.Minute},
		{100, 15 * time.Minute},
	}
	for _, c := range cases {
		if got := domain.LockDuration(c.failures, domain.AddressThreshold); got != c.want {
			t.Errorf("LockDuration(%d, 50) = %v, want %v", c.failures, got, c.want)
		}
	}
}

func TestLockDurationDegenerateThresholds(t *testing.T) {
	// Ngưỡng ≤ 1: đạt ngưỡng ngay từ lần sai đầu hoặc trước hết.
	if got := domain.LockDuration(1, 1); got != time.Minute {
		t.Errorf("LockDuration(1, 1) = %v, want 1m", got)
	}
	if got := domain.LockDuration(2, 1); got != 2*time.Minute {
		t.Errorf("LockDuration(2, 1) = %v, want 2m", got)
	}
	// Ngưỡng ≤ 0: không hợp lệ, không khóa.
	for _, f := range []int{0, 1, 5, 100} {
		if got := domain.LockDuration(f, 0); got != 0 {
			t.Errorf("LockDuration(%d, 0) = %v, want 0", f, got)
		}
		if got := domain.LockDuration(f, -5); got != 0 {
			t.Errorf("LockDuration(%d, -5) = %v, want 0", f, got)
		}
	}
	// Failures âm: không khóa.
	if got := domain.LockDuration(-1, 5); got != 0 {
		t.Errorf("LockDuration(-1, 5) = %v, want 0", got)
	}
}

func TestTooManyAttempts(t *testing.T) {
	err := domain.TooManyAttempts(90 * time.Second)
	ae := mustAppErr(t, err)
	if ae.Code != "too_many_attempts" {
		t.Fatalf("Code = %q, want too_many_attempts", ae.Code)
	}
	if ae.Kind != apperr.TooManyRequests {
		t.Fatalf("Kind = %v, want TooManyRequests", ae.Kind)
	}
	if ae.RetryAfter != 90*time.Second {
		t.Fatalf("RetryAfter = %v, want 90s", ae.RetryAfter)
	}
	if ae.Detail == "" {
		t.Fatal("Detail không được rỗng")
	}
	if !errors.Is(err, domain.ErrTooManyAttempts) {
		t.Fatalf("errors.Is(TooManyAttempts, ErrTooManyAttempts) = false, err = %v", err)
	}
	if errors.Is(err, domain.ErrSessionExpired) {
		t.Fatalf("errors.Is(TooManyAttempts, ErrSessionExpired) = true, phải false")
	}
	// Bọc lỗi quanh TooManyAttempts vẫn match sentinel.
	if !errors.Is(errors.Join(errors.New("gốc"), err), domain.ErrTooManyAttempts) {
		t.Fatalf("errors.Is với lỗi bọc quanh TooManyAttempts phải true")
	}
	// RetryAfter bằng đúng wait nhận vào; wait 0 thì không có gợi ý chờ.
	if ae := mustAppErr(t, domain.TooManyAttempts(0)); ae.RetryAfter != 0 {
		t.Fatalf("TooManyAttempts(0).RetryAfter = %v, want 0", ae.RetryAfter)
	}
}

func TestAttemptConstants(t *testing.T) {
	if domain.AttemptWindow != time.Hour {
		t.Fatalf("AttemptWindow = %v, want 1h", domain.AttemptWindow)
	}
	if domain.AccountThreshold != 5 {
		t.Fatalf("AccountThreshold = %d, want 5", domain.AccountThreshold)
	}
	if domain.AddressThreshold != 50 {
		t.Fatalf("AddressThreshold = %d, want 50", domain.AddressThreshold)
	}
}
