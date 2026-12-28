package domain_test

import (
	"bytes"
	"encoding/base64"
	"testing"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

func pendingAccount() *domain.Account {
	return domain.NewAccount(uuid.New(), domain.KindStaff, "Chu@minibox.vn", "chu@minibox.vn", "Chu", t0)
}

func TestActivationTokenUsedTwice(t *testing.T) {
	tok := domain.NewActivationToken(uuid.New(), uuid.New(), []byte("h"), t0)
	if err := tok.Use(t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	err := tok.Use(t0.Add(2 * time.Hour))
	if mustAppErr(t, err).Code != "activation_link_invalid" {
		t.Fatalf("err = %v", err)
	}
}

func TestActivationTokenExpiry(t *testing.T) {
	tok := domain.NewActivationToken(uuid.New(), uuid.New(), []byte("h"), t0)
	err := tok.Use(t0.Add(24 * time.Hour))
	if mustAppErr(t, err).Code != "activation_link_invalid" {
		t.Fatalf("đúng 24 giờ phải hết hạn, err = %v", err)
	}
	tok = domain.NewActivationToken(uuid.New(), uuid.New(), []byte("h"), t0)
	if err := tok.Use(t0.Add(24*time.Hour - time.Second)); err != nil {
		t.Fatalf("trước 24 giờ phải dùng được: %v", err)
	}
}

func TestCanSignIn(t *testing.T) {
	a := pendingAccount()
	if a.CanSignIn() {
		t.Fatal("pending không được đăng nhập")
	}
	if err := a.Activate("hash", t0); err != nil {
		t.Fatal(err)
	}
	if !a.CanSignIn() {
		t.Fatal("active phải đăng nhập được")
	}
	locked := domain.RestoreAccount(uuid.New(), domain.KindStaff, "a@b.vn", "a@b.vn", nil, "A", "hash",
		domain.StatusLocked, 2, t0, t0)
	if locked.CanSignIn() {
		t.Fatal("locked không được đăng nhập")
	}
}

func TestActivateOnlyPending(t *testing.T) {
	a := pendingAccount()
	if err := a.Activate("h1", t0); err != nil {
		t.Fatal(err)
	}
	err := a.Activate("h2", t0)
	if mustAppErr(t, err).Code != "activation_link_invalid" {
		t.Fatalf("err = %v", err)
	}
	if a.PasswordHash() != "h1" {
		t.Fatal("mật khẩu bị ghi đè")
	}
}

func TestNewSecret(t *testing.T) {
	plain, hash := domain.NewSecret()
	raw, err := base64.RawURLEncoding.DecodeString(plain)
	if err != nil || len(raw) != 32 {
		t.Fatalf("plain phải là 32 byte base64, len = %d, err = %v", len(raw), err)
	}
	if !bytes.Equal(hash, domain.HashSecret(plain)) || len(hash) != 32 {
		t.Fatal("hash không khớp HashSecret")
	}
	other, _ := domain.NewSecret()
	if other == plain {
		t.Fatal("hai bí mật trùng nhau")
	}
}

func TestAccountTouch(t *testing.T) {
	a := pendingAccount()
	touchAt := t0.Add(2 * time.Hour)
	a.Touch(touchAt)
	if !a.UpdatedAt().Equal(touchAt) {
		t.Fatalf("Touch UpdatedAt = %v, want %v", a.UpdatedAt(), touchAt)
	}
	if a.Status() != domain.StatusPending || a.PasswordHash() != "" || a.Version() != 1 ||
		!a.CreatedAt().Equal(t0) || a.Email() != "Chu@minibox.vn" {
		t.Fatalf("Touch đổi trường khác: status=%q hash=%q version=%d created=%v", a.Status(), a.PasswordHash(), a.Version(), a.CreatedAt())
	}
}

func TestAccountSavedMovesVersion(t *testing.T) {
	a := pendingAccount()
	a.Saved(2)
	if a.Version() != 2 {
		t.Fatalf("Version = %d", a.Version())
	}
}

func TestAccountLockAndUnlock(t *testing.T) {
	later := t0.Add(time.Hour)

	pending := pendingAccount()
	if err := pending.Lock(later); err != nil {
		t.Fatalf("khóa pending: %v", err)
	}
	if pending.Status() != domain.StatusLocked || !pending.UpdatedAt().Equal(later) {
		t.Fatalf("sau khóa Status = %q, UpdatedAt = %v", pending.Status(), pending.UpdatedAt())
	}
	err := pending.Lock(later)
	if mustAppErr(t, err).Code != "account_state_invalid" {
		t.Fatalf("khóa lần hai err = %v", err)
	}
	if pending.Status() != domain.StatusLocked {
		t.Fatal("khóa lần hai làm đổi trạng thái")
	}
	// Chưa có mật khẩu nên mở khóa quay về pending.
	unlockAt := later.Add(time.Hour)
	if err := pending.Unlock(unlockAt); err != nil {
		t.Fatalf("mở khóa pending: %v", err)
	}
	if pending.Status() != domain.StatusPending {
		t.Fatalf("mở khóa chưa mật khẩu Status = %q, muốn pending", pending.Status())
	}
	if !pending.UpdatedAt().Equal(unlockAt) {
		t.Fatalf("Unlock UpdatedAt = %v, want %v", pending.UpdatedAt(), unlockAt)
	}

	active := pendingAccount()
	if err := active.Activate("hash", t0); err != nil {
		t.Fatal(err)
	}
	if err := active.Lock(later); err != nil {
		t.Fatalf("khóa active: %v", err)
	}
	if active.CanSignIn() {
		t.Fatal("locked không được đăng nhập")
	}
	if err := active.Unlock(later); err != nil {
		t.Fatalf("mở khóa active: %v", err)
	}
	if active.Status() != domain.StatusActive || active.PasswordHash() != "hash" || !active.CanSignIn() {
		t.Fatalf("mở khóa có mật khẩu Status = %q, hash = %q", active.Status(), active.PasswordHash())
	}

	for _, a := range []*domain.Account{pendingAccount(), func() *domain.Account {
		a := pendingAccount()
		if err := a.Activate("hash", t0); err != nil {
			t.Fatal(err)
		}
		return a
	}()} {
		err := a.Unlock(later)
		if mustAppErr(t, err).Code != "account_state_invalid" {
			t.Fatalf("mở khóa khi không locked err = %v", err)
		}
	}
}

func TestAccountResetAccess(t *testing.T) {
	later := t0.Add(time.Hour)

	active := pendingAccount()
	if err := active.Activate("hash", t0); err != nil {
		t.Fatal(err)
	}
	if err := active.ResetAccess(later); err != nil {
		t.Fatalf("đặt lại active: %v", err)
	}
	if active.Status() != domain.StatusPending || active.PasswordHash() != "" || active.CanSignIn() ||
		!active.UpdatedAt().Equal(later) {
		t.Fatalf("sau đặt lại Status = %q, hash = %q", active.Status(), active.PasswordHash())
	}

	pending := pendingAccount()
	if err := pending.ResetAccess(later); err != nil {
		t.Fatalf("đặt lại pending: %v", err)
	}
	if pending.Status() != domain.StatusPending || pending.PasswordHash() != "" {
		t.Fatalf("pending sau đặt lại Status = %q, hash = %q", pending.Status(), pending.PasswordHash())
	}

	locked := pendingAccount()
	if err := locked.Activate("hash", t0); err != nil {
		t.Fatal(err)
	}
	if err := locked.Lock(t0); err != nil {
		t.Fatal(err)
	}
	err := locked.ResetAccess(later)
	if mustAppErr(t, err).Code != "account_state_invalid" {
		t.Fatalf("đặt lại locked err = %v", err)
	}
	if locked.Status() != domain.StatusLocked || locked.PasswordHash() != "hash" {
		t.Fatal("đặt lại locked làm đổi trạng thái hoặc mật khẩu")
	}
}
