package currentuser_test

import (
	"context"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/currentuser"
)

func TestWithFrom(t *testing.T) {
	u := currentuser.User{
		ID:                    uuid.NewV7(),
		Kind:                  "staff",
		AuthenticatedAt:       time.Unix(1_800_000_000, 0),
		AuthenticationMethods: []string{"pwd"},
	}
	got, ok := currentuser.From(currentuser.With(context.Background(), u))
	if !ok || got.ID != u.ID || got.Kind != u.Kind || !got.AuthenticatedAt.Equal(u.AuthenticatedAt) ||
		len(got.AuthenticationMethods) != 1 || got.AuthenticationMethods[0] != "pwd" {
		t.Fatalf("From = %+v, %v", got, ok)
	}
}

func TestFromEmpty(t *testing.T) {
	if u, ok := currentuser.From(context.Background()); ok {
		t.Fatalf("ctx rỗng phải không có người dùng, got %+v", u)
	}
}
