package domain_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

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
