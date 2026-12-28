// Package currentuser mang người dùng đã xác thực trong context của request.
package currentuser

import (
	"context"
	"time"

	"uuid"
)

// User là người dùng đã xác thực, lấy từ access token.
type User struct {
	// ID là id tài khoản (claim sub).
	ID uuid.UUID
	// Kind là loại tài khoản, ví dụ "staff" hoặc "customer".
	Kind string
	// AuthenticatedAt là lần xác thực gần nhất (claim auth_time).
	AuthenticatedAt time.Time
	// AuthenticationMethods là các cách đã dùng để xác thực (claim amr).
	AuthenticationMethods []string
	// Permissions là các mã quyền theo phạm vi (claim perms): "*", "farm:<mã>" hoặc "wh:<mã>".
	Permissions map[string][]string
}

type ctxKey struct{}

// With trả context con mang u.
func With(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// From lấy người dùng đã gắn bằng With; ok = false khi chưa có.
func From(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}
