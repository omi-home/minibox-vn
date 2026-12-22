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

func TestAccountSavedMovesVersion(t *testing.T) {
	a := pendingAccount()
	a.Saved(2)
	if a.Version() != 2 {
		t.Fatalf("Version = %d", a.Version())
	}
}
