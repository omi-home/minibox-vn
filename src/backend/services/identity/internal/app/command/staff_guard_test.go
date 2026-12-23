package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/domain"
)

// guardRoles là RoleRepository giả cho staff_guard_test.go: trả đúng danh mục
// vai trò cho trước và ghi số lần All được gọi.
type guardRoles struct {
	roles []*domain.Role
	calls int
	err   error
}

func (r *guardRoles) All(context.Context) ([]*domain.Role, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return r.roles, nil
}

func (r *guardRoles) ForUpdate(context.Context, string) (*domain.Role, error) {
	return nil, errors.New("không dùng trong test")
}

func (r *guardRoles) Save(context.Context, *domain.Role) error {
	return errors.New("không dùng trong test")
}

var guardNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// guardRole dựng vai trò khả biến với tập quyền cho trước để kiểm Covers.
func guardRole(code string, perms ...string) *domain.Role {
	return domain.RestoreRole(uuid.NewV7(), code, "Tên "+code, "", "", perms, 1, guardNow)
}

// guardCtx dựng context mang người thực hiện với các quyền cho trước.
func guardCtx(perms map[string][]string) context.Context {
	return currentuser.With(context.Background(), currentuser.User{
		ID:                    uuid.NewV7(),
		Kind:                  "staff",
		AuthenticatedAt:       guardNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           perms,
	})
}

func wantGuardCode(t *testing.T, err error, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != code {
		t.Fatalf("cần lỗi %s, nhận %v", code, err)
	}
}

func TestEnsureCoversGrants(t *testing.T) {
	t.Run("đủ quyền thì đạt", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"*": {domain.PermStaffRead, domain.PermAuditRead}})
		grants := []domain.Grant{
			{Assignment: domain.Assignment{RoleCode: "technical"}, Permissions: []string{domain.PermStaffRead}},
			{Assignment: domain.Assignment{RoleCode: "finance"}, Permissions: []string{domain.PermAuditRead}},
		}
		if err := ensureCoversGrants(ctx, grants); err != nil {
			t.Fatalf("đủ quyền phải đạt, nhận %v", err)
		}
	})

	t.Run("thiếu một quyền thì privilege_exceeded", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"*": {domain.PermStaffRead}})
		grants := []domain.Grant{
			{Assignment: domain.Assignment{RoleCode: "technical"},
				Permissions: []string{domain.PermStaffRead, domain.PermAuditRead}},
		}
		err := ensureCoversGrants(ctx, grants)
		wantGuardCode(t, err, "privilege_exceeded")
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Kind != apperr.Forbidden {
			t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
		}
	})

	t.Run("quyền chỉ ở wh thì privilege_exceeded", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"wh:kho-hn": {domain.PermStaffRead}})
		grants := []domain.Grant{
			{Assignment: domain.Assignment{RoleCode: "technical"}, Permissions: []string{domain.PermStaffRead}},
		}
		err := ensureCoversGrants(ctx, grants)
		wantGuardCode(t, err, "privilege_exceeded")
	})

	t.Run("không có người thực hiện thì unauthorized", func(t *testing.T) {
		grants := []domain.Grant{
			{Assignment: domain.Assignment{RoleCode: "technical"}, Permissions: []string{domain.PermStaffRead}},
		}
		err := ensureCoversGrants(context.Background(), grants)
		wantGuardCode(t, err, "unauthorized")
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Kind != apperr.Unauthorized {
			t.Fatalf("unauthorized phải là Unauthorized, nhận %v", err)
		}
	})

	t.Run("không có người thực hiện và không có grants vẫn unauthorized", func(t *testing.T) {
		err := ensureCoversGrants(context.Background(), nil)
		wantGuardCode(t, err, "unauthorized")
	})
}

func TestEnsureCoversRoles(t *testing.T) {
	roles := &guardRoles{roles: []*domain.Role{
		guardRole("technical", domain.PermStaffRead, domain.PermAuditRead),
		guardRole("warehouse", domain.PermStaffRead),
	}}

	t.Run("đủ quyền thì đạt", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"*": {domain.PermStaffRead, domain.PermAuditRead}})
		if err := ensureCoversRoles(ctx, roles, []domain.Assignment{{RoleCode: "technical"}}); err != nil {
			t.Fatalf("đủ quyền phải đạt, nhận %v", err)
		}
	})

	t.Run("thiếu một quyền thì privilege_exceeded", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"*": {domain.PermStaffRead}})
		err := ensureCoversRoles(ctx, roles, []domain.Assignment{{RoleCode: "technical"}})
		wantGuardCode(t, err, "privilege_exceeded")
	})

	t.Run("quyền chỉ ở wh thì privilege_exceeded", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"wh:kho-hn": {domain.PermStaffRead}})
		err := ensureCoversRoles(ctx, roles, []domain.Assignment{{RoleCode: "warehouse"}})
		wantGuardCode(t, err, "privilege_exceeded")
	})

	t.Run("không có người thực hiện thì unauthorized", func(t *testing.T) {
		err := ensureCoversRoles(context.Background(), roles, []domain.Assignment{{RoleCode: "warehouse"}})
		wantGuardCode(t, err, "unauthorized")
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Kind != apperr.Unauthorized {
			t.Fatalf("unauthorized phải là Unauthorized, nhận %v", err)
		}
	})

	t.Run("không có người thực hiện và assignments rỗng vẫn unauthorized", func(t *testing.T) {
		err := ensureCoversRoles(context.Background(), roles, nil)
		wantGuardCode(t, err, "unauthorized")
	})

	t.Run("assignments rỗng với người thực hiện thì đạt không cần đọc roles", func(t *testing.T) {
		r := &guardRoles{roles: roles.roles}
		ctx := guardCtx(map[string][]string{"*": {}})
		if err := ensureCoversRoles(ctx, r, nil); err != nil {
			t.Fatalf("assignments rỗng phải đạt, nhận %v", err)
		}
		if r.calls != 0 {
			t.Fatalf("All gọi %d lần với assignments rỗng, muốn 0", r.calls)
		}
	})

	t.Run("mã vai trò lạ thì assignment_invalid", func(t *testing.T) {
		ctx := guardCtx(map[string][]string{"*": domain.Permissions()})
		err := ensureCoversRoles(ctx, roles, []domain.Assignment{{RoleCode: "khong-ton-tai"}})
		wantGuardCode(t, err, "assignment_invalid")
	})

	t.Run("lỗi đọc roles được trả nguyên", func(t *testing.T) {
		boom := errors.New("đọc vai trò hỏng")
		r := &guardRoles{err: boom}
		ctx := guardCtx(map[string][]string{"*": domain.Permissions()})
		err := ensureCoversRoles(ctx, r, []domain.Assignment{{RoleCode: "warehouse"}})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, muốn đúng %v", err, boom)
		}
	})
}
