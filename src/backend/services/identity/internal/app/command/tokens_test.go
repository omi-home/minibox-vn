package command

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

var tokensNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// tokensIssuer là TokenIssuer giả, đếm lần cấp và ghi chủ thể của lần cấp gần nhất.
type tokensIssuer struct {
	calls int
	last  app.TokenSubject
}

func (i *tokensIssuer) Issue(s app.TokenSubject) (string, time.Time, error) {
	i.calls++
	i.last = s
	return "access-token", tokensNow.Add(5 * time.Minute), nil
}

// failingAssignments là AssignmentRepository giả, đếm lần gọi Grants và trả đúng lỗi err.
type failingAssignments struct {
	app.AssignmentRepository
	calls int
	err   error
}

func (r *failingAssignments) Grants(context.Context, uuid.UUID) ([]domain.Grant, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return []domain.Grant{{
		Assignment:  domain.Assignment{RoleCode: domain.OwnerRole},
		Permissions: domain.Permissions(),
	}}, nil
}

func tokensAccount(t *testing.T) *domain.Account {
	t.Helper()
	return domain.RestoreAccount(uuid.NewV7(), domain.KindStaff, "chu@minibox.vn", "chu@minibox.vn", nil,
		"Chủ", "hash", domain.StatusActive, 1, tokensNow.Add(-time.Hour), tokensNow.Add(-time.Hour))
}

func tokensSession(t *testing.T, a *domain.Account, mfa bool) domain.Session {
	t.Helper()
	s := domain.NewSession(uuid.NewV7(), a.ID(), tokensNow)
	if mfa {
		if err := s.ConfirmMFA(tokensNow); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// Phiên có mfa mà Grants lỗi: issueTokens phải trả đúng lỗi đó, không gọi issuer và không cấp token.
// Nếu lỗi này bị nuốt, token được cấp sẽ thiếu quyền và người dùng MFA bị 403 khắp nơi mà không test nào bắt được.
func TestIssueTokensReturnsGrantsErrorWithoutIssuing(t *testing.T) {
	a := tokensAccount(t)
	s := tokensSession(t, a, true)
	boom := errors.New("đọc phân công hỏng")
	assignments := &failingAssignments{err: boom}
	issuer := &tokensIssuer{}

	got, err := issueTokens(context.Background(), issuer, assignments, a, s, "refresh-plain")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn bọc đúng %v", err, boom)
	}
	if got != (app.Tokens{}) {
		t.Fatalf("Tokens = %+v, muốn rỗng", got)
	}
	if assignments.calls != 1 {
		t.Fatalf("Grants gọi %d lần, muốn 1", assignments.calls)
	}
	if issuer.calls != 0 {
		t.Fatalf("issuer gọi %d lần khi Grants lỗi, muốn 0", issuer.calls)
	}
}

// Phiên chỉ pwd: không đọc quyền, token mang đúng danh sách quyền rỗng.
func TestIssueTokensPasswordOnlySkipsGrants(t *testing.T) {
	a := tokensAccount(t)
	s := tokensSession(t, a, false)
	assignments := &failingAssignments{err: errors.New("không được gọi")}
	issuer := &tokensIssuer{}

	got, err := issueTokens(context.Background(), issuer, assignments, a, s, "refresh-plain")
	if err != nil {
		t.Fatalf("issueTokens: %v", err)
	}
	if assignments.calls != 0 {
		t.Fatalf("Grants gọi %d lần với phiên chỉ pwd, muốn 0", assignments.calls)
	}
	if issuer.calls != 1 {
		t.Fatalf("issuer gọi %d lần, muốn 1", issuer.calls)
	}
	if len(issuer.last.Permissions) != 0 {
		t.Fatalf("Permissions = %v, muốn rỗng", issuer.last.Permissions)
	}
	if !slices.Equal(issuer.last.Methods, []string{"pwd"}) {
		t.Fatalf("Methods = %v, muốn [pwd]", issuer.last.Methods)
	}
	if !issuer.last.AuthTime.Equal(s.AuthenticatedAt()) {
		t.Fatalf("AuthTime = %v, muốn %v", issuer.last.AuthTime, s.AuthenticatedAt())
	}
	if got.AccessToken != "access-token" || got.RefreshToken != "refresh-plain" ||
		!got.SessionExpiresAt.Equal(s.ExpiresAt()) {
		t.Fatalf("Tokens = %+v", got)
	}
}
