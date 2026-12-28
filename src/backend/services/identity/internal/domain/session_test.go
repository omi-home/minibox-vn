package domain_test

import (
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/services/identity/internal/domain"
)

var t0 = time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)

func newSession() domain.Session {
	return domain.NewSession(uuid.New(), uuid.New(), t0)
}

func TestSessionRefreshAtIdleBoundary(t *testing.T) {
	s := newSession()
	if err := s.Refresh(t0.Add(29*time.Minute + 59*time.Second)); err != nil {
		t.Fatalf("29:59 phải làm mới được: %v", err)
	}
	s = newSession()
	err := s.Refresh(t0.Add(30 * time.Minute))
	if mustAppErr(t, err).Code != "session_expired" {
		t.Fatalf("30:00 phải hết hạn, err = %v", err)
	}
}

func TestSessionAbsoluteExpiryDespiteRefresh(t *testing.T) {
	s := newSession()
	now := t0
	for now.Add(20 * time.Minute).Before(t0.Add(8 * time.Hour)) {
		now = now.Add(20 * time.Minute)
		if err := s.Refresh(now); err != nil {
			t.Fatalf("tại %v: %v", now.Sub(t0), err)
		}
	}
	err := s.Refresh(t0.Add(8 * time.Hour))
	if mustAppErr(t, err).Code != "session_expired" {
		t.Fatalf("đúng 8 giờ phải hết hạn, err = %v", err)
	}
	if !s.ExpiresAt().Equal(t0.Add(8 * time.Hour)) {
		t.Fatalf("ExpiresAt đổi: %v", s.ExpiresAt())
	}
}

func TestSessionRevokedCannotRefresh(t *testing.T) {
	s := newSession()
	s.Revoke(t0.Add(time.Minute))
	err := s.Refresh(t0.Add(2 * time.Minute))
	if mustAppErr(t, err).Code != "session_expired" {
		t.Fatalf("err = %v", err)
	}
}

func TestSessionRevokeKeepsFirstTime(t *testing.T) {
	s := newSession()
	first := t0.Add(time.Minute)
	s.Revoke(first)
	s.Revoke(t0.Add(time.Hour))
	if got := s.RevokedAt(); got == nil || !got.Equal(first) {
		t.Fatalf("RevokedAt = %v", got)
	}
}

func TestFailedRefreshKeepsState(t *testing.T) {
	s := newSession()
	_ = s.Refresh(t0.Add(time.Hour))
	if !s.LastRefreshedAt().Equal(t0) {
		t.Fatalf("LastRefreshedAt đổi: %v", s.LastRefreshedAt())
	}
}

func TestNewSessionHasPasswordMethodOnly(t *testing.T) {
	if got := newSession().Methods(); !slices.Equal(got, []string{"pwd"}) {
		t.Fatalf("Methods() = %v, cần [pwd]", got)
	}
}

func TestConfirmMFAAddsMethodAndAuthTime(t *testing.T) {
	s := newSession()
	now := t0.Add(5 * time.Minute)
	if err := s.ConfirmMFA(now); err != nil {
		t.Fatal(err)
	}
	if got := s.Methods(); !slices.Equal(got, []string{"pwd", "mfa"}) {
		t.Fatalf("Methods() = %v, cần [pwd mfa]", got)
	}
	if !s.AuthenticatedAt().Equal(now) {
		t.Fatalf("AuthenticatedAt = %v, cần %v", s.AuthenticatedAt(), now)
	}
	if !s.ExpiresAt().Equal(t0.Add(8 * time.Hour)) {
		t.Fatalf("ExpiresAt đổi: %v", s.ExpiresAt())
	}
	if !s.LastRefreshedAt().Equal(t0) {
		t.Fatalf("LastRefreshedAt đổi: %v", s.LastRefreshedAt())
	}
}

func TestConfirmMFATwiceDoesNotDuplicateMethod(t *testing.T) {
	s := newSession()
	if err := s.ConfirmMFA(t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	atSecondCall := t0.Add(2 * time.Minute)
	if err := s.ConfirmMFA(atSecondCall); err != nil {
		t.Fatal(err)
	}
	if got := s.Methods(); !slices.Equal(got, []string{"pwd", "mfa"}) {
		t.Fatalf("gọi hai lần ra %v, cần [pwd mfa]", got)
	}
	if !s.AuthenticatedAt().Equal(atSecondCall) {
		t.Fatalf("AuthenticatedAt khi gọi lần hai = %v, cần %v", s.AuthenticatedAt(), atSecondCall)
	}
}

func TestConfirmMFAOnExpiredOrRevokedSessionFails(t *testing.T) {
	expired := newSession()
	if err := expired.ConfirmMFA(t0.Add(8 * time.Hour)); mustAppErr(t, err).Code != "session_expired" {
		t.Fatalf("phiên hết hạn: err = %v", err)
	}
	if got := expired.Methods(); !slices.Equal(got, []string{"pwd"}) {
		t.Fatalf("phiên hết hạn sau ConfirmMFA hỏng: %v", got)
	}

	revoked := newSession()
	revoked.Revoke(t0.Add(time.Minute))
	if err := revoked.ConfirmMFA(t0.Add(2 * time.Minute)); mustAppErr(t, err).Code != "session_expired" {
		t.Fatalf("phiên đã thu hồi: err = %v", err)
	}
	if got := revoked.Methods(); !slices.Equal(got, []string{"pwd"}) {
		t.Fatalf("phiên đã thu hồi sau ConfirmMFA hỏng: %v", got)
	}
}

func TestConfirmMFAAtIdleTimeoutMatchesRefresh(t *testing.T) {
	atBoundary := t0.Add(domain.SessionIdleTimeout)

	refreshSession := newSession()
	refreshErr := refreshSession.Refresh(atBoundary)
	if mustAppErr(t, refreshErr).Code != "session_expired" {
		t.Fatalf("Refresh tại mốc nhàn rỗi: err = %v", refreshErr)
	}

	confirmSession := newSession()
	confirmErr := confirmSession.ConfirmMFA(atBoundary)
	if mustAppErr(t, confirmErr).Code != mustAppErr(t, refreshErr).Code {
		t.Fatalf("ConfirmMFA tại mốc nhàn rỗi = %v, Refresh = %v", confirmErr, refreshErr)
	}
	if got := confirmSession.Methods(); !slices.Equal(got, []string{"pwd"}) {
		t.Fatalf("phiên nhàn rỗi sau ConfirmMFA hỏng: %v", got)
	}
	if !confirmSession.AuthenticatedAt().Equal(t0) {
		t.Fatalf("AuthenticatedAt đổi sau ConfirmMFA hỏng: %v", confirmSession.AuthenticatedAt())
	}

	okSession := newSession()
	if err := okSession.ConfirmMFA(atBoundary.Add(-time.Second)); err != nil {
		t.Fatalf("ConfirmMFA trước mốc nhàn rỗi phải đạt: %v", err)
	}
}
