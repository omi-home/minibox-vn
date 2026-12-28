package command

import (
	"context"
	"fmt"
	"slices"

	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// issueTokens cấp cặp token cho phiên s của tài khoản a, kèm refresh token dạng gốc đã lưu băm.
// Chỉ phiên đã xác thực "mfa" mới được đọc quyền và mang quyền trong token.
// Phải gọi trong transaction đã lưu phiên, để cấp lỗi thì phiên cũng không đổi.
func issueTokens(ctx context.Context, issuer app.TokenIssuer, assignments app.AssignmentRepository,
	a *domain.Account, s domain.Session, refreshPlain string) (app.Tokens, error) {
	subject := app.TokenSubject{Account: *a, AuthTime: s.AuthenticatedAt(), Methods: s.Methods()}
	if slices.Contains(subject.Methods, "mfa") {
		grants, err := assignments.Grants(ctx, a.ID())
		if err != nil {
			return app.Tokens{}, fmt.Errorf("đọc phân công: %w", err)
		}
		subject.Permissions = domain.EffectivePermissions(grants)
	}
	access, accessExp, err := issuer.Issue(subject)
	if err != nil {
		return app.Tokens{}, fmt.Errorf("cấp access token: %w", err)
	}
	return app.Tokens{
		AccessToken: access, AccessTokenExpiresAt: accessExp,
		RefreshToken: refreshPlain, SessionExpiresAt: s.ExpiresAt(),
	}, nil
}
