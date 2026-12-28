package command_test

import (
	"context"
	"testing"

	"minibox/services/identity/internal/domain"
)

func TestLogoutRevokesSessionAndIsIdempotent(t *testing.T) {
	e := newSessionEnv(t)
	ctx := context.Background()
	token, _ := e.signIn(t, domain.StatusActive)

	for range 2 {
		if err := e.logout.Handle(ctx, token); err != nil {
			t.Fatalf("đăng xuất: %v", err)
		}
	}
	_, err := e.refresh.Handle(ctx, token)
	wantSessionExpired(t, err)
}

func TestLogoutUnknownTokenSucceeds(t *testing.T) {
	e := newSessionEnv(t)
	if err := e.logout.Handle(context.Background(), "khong-co"); err != nil {
		t.Fatalf("đăng xuất token lạ: %v", err)
	}
}
