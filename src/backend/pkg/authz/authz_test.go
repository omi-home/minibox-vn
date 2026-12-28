package authz_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/authz"
	"minibox/pkg/currentuser"
)

func ctxWith(u currentuser.User) context.Context {
	return currentuser.With(context.Background(), u)
}

func staffWith(amr []string, authTime time.Time, perms map[string][]string) currentuser.User {
	return currentuser.User{
		ID:                    uuid.NewV7(),
		Kind:                  "staff",
		AuthenticatedAt:       authTime,
		AuthenticationMethods: amr,
		Permissions:           perms,
	}
}

func assertApperr(t *testing.T, err error, kind apperr.Kind, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("err = %v, muốn *apperr.Error kind=%v code=%q", err, kind, code)
	}
	if ae.Kind != kind || ae.Code != code {
		t.Fatalf("err = kind=%v code=%q detail=%q, muốn kind=%v code=%q", ae.Kind, ae.Code, ae.Detail, kind, code)
	}
}

func TestNoUserUnauthorized(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	assertApperr(t, authz.MFA(ctx), apperr.Unauthorized, "unauthorized")
	assertApperr(t, authz.Ensure(ctx, "identity.staff.read", authz.Global), apperr.Unauthorized, "unauthorized")
	assertApperr(t, authz.RecentMFA(ctx, now, authz.StepUpMaxAge), apperr.Unauthorized, "unauthorized")
}

func TestMFAGatesStaff(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// Staff thiếu "mfa" trong amr → Forbidden mfa_required.
	staffNoMFA := ctxWith(staffWith([]string{"pwd"}, now, nil))
	assertApperr(t, authz.MFA(staffNoMFA), apperr.Forbidden, "mfa_required")

	// Staff đủ "mfa" → không lỗi.
	staffMFA := ctxWith(staffWith([]string{"pwd", "mfa"}, now, nil))
	if err := authz.MFA(staffMFA); err != nil {
		t.Fatalf("staff có mfa phải đạt, got %v", err)
	}

	// Customer được miễn, dù amr chỉ có "pwd".
	customer := ctxWith(currentuser.User{ID: uuid.NewV7(), Kind: "customer", AuthenticatedAt: now, AuthenticationMethods: []string{"pwd"}})
	if err := authz.MFA(customer); err != nil {
		t.Fatalf("customer được miễn mfa, got %v", err)
	}

	// Kind lạ khác "customer" cũng cần mfa: mặc định chặn, chỉ customer được miễn (F-34).
	unknownKind := ctxWith(currentuser.User{ID: uuid.NewV7(), Kind: "support", AuthenticatedAt: now, AuthenticationMethods: []string{"pwd"}})
	assertApperr(t, authz.MFA(unknownKind), apperr.Forbidden, "mfa_required")
}

func TestEnsureScopeMatrix(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// Quyền ở "*" dùng được cho mọi scope.
	globalHolder := ctxWith(staffWith([]string{"pwd", "mfa"}, now, map[string][]string{
		"*": {"identity.staff.read"},
	}))
	for _, scope := range []string{authz.Global, "wh:kho-hn", "wh:kho-hcm", "farm:farm-01"} {
		if err := authz.Ensure(globalHolder, "identity.staff.read", scope); err != nil {
			t.Fatalf("quyền ở * phải dùng được cho scope %q, got %v", scope, err)
		}
	}

	// Quyền chỉ ở "wh:kho-hn" thì chỉ khớp đúng scope đó; "*" và kho khác bị Forbidden forbidden.
	scopedHolder := ctxWith(staffWith([]string{"pwd", "mfa"}, now, map[string][]string{
		"wh:kho-hn": {"identity.staff.read"},
	}))
	if err := authz.Ensure(scopedHolder, "identity.staff.read", "wh:kho-hn"); err != nil {
		t.Fatalf("quyền ở wh:kho-hn phải khớp đúng scope, got %v", err)
	}
	assertApperr(t, authz.Ensure(scopedHolder, "identity.staff.read", "*"), apperr.Forbidden, "forbidden")
	assertApperr(t, authz.Ensure(scopedHolder, "identity.staff.read", "wh:kho-hcm"), apperr.Forbidden, "forbidden")

	// Permission khác mã → Forbidden forbidden dù ở đúng scope.
	assertApperr(t, authz.Ensure(scopedHolder, "identity.staff.manage", "wh:kho-hn"), apperr.Forbidden, "forbidden")
	assertApperr(t, authz.Ensure(globalHolder, "identity.staff.manage", "wh:kho-hn"), apperr.Forbidden, "forbidden")
}

func TestEnsureChecksMFAFirst(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// Staff thiếu mfa, dù quyền ở * đầy đủ, Ensure vẫn báo mfa_required (MFA chạy trước quyền).
	noMFAWithPerm := ctxWith(staffWith([]string{"pwd"}, now, map[string][]string{
		"*": {"identity.staff.read"},
	}))
	assertApperr(t, authz.Ensure(noMFAWithPerm, "identity.staff.read", authz.Global), apperr.Forbidden, "mfa_required")
}

func TestRecentMFAEdgeCases(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// auth_time cách đúng 5 phút còn đạt (≤).
	atFive := ctxWith(staffWith([]string{"pwd", "mfa"}, now.Add(-authz.StepUpMaxAge), nil))
	if err := authz.RecentMFA(atFive, now, authz.StepUpMaxAge); err != nil {
		t.Fatalf("cách đúng 5 phút phải đạt, got %v", err)
	}

	// Quá 5 phút 1 nano giây → StepUpRequired step_up_required (F-37).
	atPast := ctxWith(staffWith([]string{"pwd", "mfa"}, now.Add(-authz.StepUpMaxAge-time.Nanosecond), nil))
	assertApperr(t, authz.RecentMFA(atPast, now, authz.StepUpMaxAge), apperr.StepUpRequired, "step_up_required")

	// Thiếu "mfa" dù auth_time mới → StepUpRequired step_up_required.
	noMFAFresh := ctxWith(staffWith([]string{"pwd"}, now, nil))
	assertApperr(t, authz.RecentMFA(noMFAFresh, now, authz.StepUpMaxAge), apperr.StepUpRequired, "step_up_required")
}

func TestConstants(t *testing.T) {
	if authz.Global != "*" {
		t.Fatalf("Global = %q, muốn %q", authz.Global, "*")
	}
	if authz.StepUpMaxAge != 5*time.Minute {
		t.Fatalf("StepUpMaxAge = %v, muốn 5m", authz.StepUpMaxAge)
	}
}
