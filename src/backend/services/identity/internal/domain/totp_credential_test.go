package domain_test

import (
	"bytes"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
)

var totpSecret = []byte("12345678901234567890")

func newTOTPCredential() *domain.TOTPCredential {
	return domain.NewTOTPCredential(uuid.New(), uuid.New(), totpSecret, t0)
}

func TestTOTPCredentialConfirm(t *testing.T) {
	c := newTOTPCredential()
	if c.Confirmed() {
		t.Fatal("mới tạo không được xác nhận")
	}
	now := time.Unix(1111111109, 0)
	if err := c.Confirm(domain.TOTPCode(totpSecret, now.Unix()/30), now); err != nil {
		t.Fatal(err)
	}
	if !c.Confirmed() {
		t.Fatal("xác nhận đúng mã phải Confirmed()")
	}
}

func TestTOTPCredentialConfirmTwice(t *testing.T) {
	c := newTOTPCredential()
	now := time.Unix(1111111109, 0)
	if err := c.Confirm(domain.TOTPCode(totpSecret, now.Unix()/30), now); err != nil {
		t.Fatal(err)
	}
	// Lần hai: mã của bước mới, đúng về mặt thuật toán, nhưng đã xác nhận rồi.
	later := now.Add(time.Minute)
	err := c.Confirm(domain.TOTPCode(totpSecret, later.Unix()/30), later)
	if mustAppErr(t, err).Code != "mfa_already_enabled" {
		t.Fatalf("err = %v", err)
	}
}

func TestTOTPCredentialVerifyUnconfirmed(t *testing.T) {
	c := newTOTPCredential()
	now := time.Unix(1111111109, 0)
	err := c.Verify(domain.TOTPCode(totpSecret, now.Unix()/30), now)
	if mustAppErr(t, err).Code != "mfa_not_enabled" {
		t.Fatalf("err = %v", err)
	}
}

func TestTOTPCredentialReplayedCode(t *testing.T) {
	c := newTOTPCredential()
	now := time.Unix(1111111109, 0)
	code := domain.TOTPCode(totpSecret, now.Unix()/30)
	if err := c.Confirm(code, now); err != nil {
		t.Fatal(err)
	}
	err := c.Verify(code, now)
	if mustAppErr(t, err).Code != "mfa_code_invalid" {
		t.Fatalf("dùng lại mã vừa dùng phải bị từ chối, err = %v", err)
	}
}

func TestTOTPCredentialWrongCode(t *testing.T) {
	c := newTOTPCredential()
	now := time.Unix(1111111109, 0)
	wrong := domain.TOTPCode([]byte("wrong-secret-wrong12"), now.Unix()/30)
	if wrong == domain.TOTPCode(totpSecret, now.Unix()/30) {
		t.Skip("secret sai tình cờ cho cùng mã")
	}
	if err := c.Confirm(wrong, now); mustAppErrCode(err) != "mfa_code_invalid" {
		t.Fatalf("Confirm mã sai: err = %v", err)
	}
	if c.Confirmed() {
		t.Fatal("mã sai không được xác nhận")
	}

	confirmed := domain.RestoreTOTPCredential(uuid.New(), uuid.New(), totpSecret, &t0, nil, t0, t0)
	if err := confirmed.Verify(wrong, now); mustAppErrCode(err) != "mfa_code_invalid" {
		t.Fatalf("Verify mã sai: err = %v", err)
	}
	// Mã sai không được ghi bước đã dùng: mã đúng cùng thời điểm vẫn dùng được.
	if err := confirmed.Verify(domain.TOTPCode(totpSecret, now.Unix()/30), now); err != nil {
		t.Fatalf("mã đúng sau mã sai phải dùng được: %v", err)
	}
}

func TestTOTPCredentialRestoreConfirmed(t *testing.T) {
	confirmedAt := t0.Add(time.Hour)
	lastStep := int64(37037036)
	c := domain.RestoreTOTPCredential(uuid.New(), uuid.New(), totpSecret, &confirmedAt, &lastStep, t0, confirmedAt)
	if !c.Confirmed() {
		t.Fatal("có confirmed_at phải Confirmed()")
	}
	if got := c.ConfirmedAt(); got == nil || !got.Equal(confirmedAt) {
		t.Fatalf("ConfirmedAt = %v", got)
	}
	if got := c.LastUsedStep(); got == nil || *got != lastStep {
		t.Fatalf("LastUsedStep = %v, want %v", got, lastStep)
	}
}

func TestTOTPCredentialGetters(t *testing.T) {
	id, accountID := uuid.New(), uuid.New()
	c := domain.NewTOTPCredential(id, accountID, totpSecret, t0)
	if c.ID() != id {
		t.Fatalf("ID = %v", c.ID())
	}
	if c.AccountID() != accountID {
		t.Fatalf("AccountID = %v", c.AccountID())
	}
	if !bytes.Equal(c.Secret(), totpSecret) {
		t.Fatal("Secret không khớp")
	}
	if got := c.ConfirmedAt(); got != nil {
		t.Fatalf("ConfirmedAt = %v, want nil", got)
	}
	if got := c.LastUsedStep(); got != nil {
		t.Fatalf("LastUsedStep = %v, want nil", got)
	}
	if !c.CreatedAt().Equal(t0) || !c.UpdatedAt().Equal(t0) {
		t.Fatalf("CreatedAt/UpdatedAt = %v/%v", c.CreatedAt(), c.UpdatedAt())
	}
	now := time.Unix(1111111109, 0)
	if err := c.Confirm(domain.TOTPCode(totpSecret, now.Unix()/30), now); err != nil {
		t.Fatal(err)
	}
	if got := c.ConfirmedAt(); got == nil || !got.Equal(now) {
		t.Fatalf("ConfirmedAt sau Confirm = %v", got)
	}
	if got := c.LastUsedStep(); got == nil || *got != now.Unix()/30 {
		t.Fatalf("LastUsedStep sau Confirm = %v", got)
	}
	if !c.UpdatedAt().Equal(now) {
		t.Fatalf("UpdatedAt sau Confirm = %v", c.UpdatedAt())
	}
}

func mustAppErrCode(err error) string {
	if err == nil {
		return "<nil>"
	}
	e, ok := err.(*apperr.Error)
	if !ok {
		return err.Error()
	}
	return e.Code
}
