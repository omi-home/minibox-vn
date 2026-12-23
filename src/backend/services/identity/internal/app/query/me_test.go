package query_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
)

type directTx struct{}

func (directTx) Do(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

type fakeAccounts struct {
	app.AccountRepository
	byID map[uuid.UUID]*domain.Account
}

func (r fakeAccounts) ByID(_ context.Context, id uuid.UUID) (*domain.Account, error) {
	if a, ok := r.byID[id]; ok {
		return a, nil
	}
	return nil, apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
}

// fakeMFA là fake MFAStatusReader: enabled báo đã xác nhận MFA.
type fakeMFA struct {
	enabled map[uuid.UUID]bool
}

func (r fakeMFA) Enabled(_ context.Context, id uuid.UUID) (bool, error) {
	return r.enabled[id], nil
}

// fakeAssignments là stub AssignmentRepository cho test.
type fakeAssignments struct {
	app.AssignmentRepository
	grants map[uuid.UUID][]domain.Grant
}

func (r fakeAssignments) Grants(_ context.Context, id uuid.UUID) ([]domain.Grant, error) {
	return r.grants[id], nil
}

// meOptions giữ trạng thái MFA và phân công giả cho từng tài khoản.
type meOptions struct {
	enabled map[uuid.UUID]bool
	grants  map[uuid.UUID][]domain.Grant
}

func newMeWith(opts meOptions, accounts ...*domain.Account) *query.Me {
	repo := fakeAccounts{byID: map[uuid.UUID]*domain.Account{}}
	for _, a := range accounts {
		repo.byID[a.ID()] = a
	}
	return query.NewMe(directTx{}, repo, fakeMFA{enabled: opts.enabled}, fakeAssignments{grants: opts.grants})
}

func newMe(accounts ...*domain.Account) *query.Me {
	return newMeWith(meOptions{}, accounts...)
}

func account(status domain.AccountStatus) *domain.Account {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	return domain.RestoreAccount(uuid.NewV7(), domain.KindStaff, "Chu@Minibox.vn", "chu@minibox.vn", nil,
		"Chủ shop", "cur$x", status, 1, now, now)
}

// TestMeReturnsProfile kiểm tra hồ sơ kèm trạng thái MFA và phân công.
// Chưa đăng ký và đăng ký dở đều false; đã xác nhận thì true; Roles kèm phạm vi farm và kho.
func TestMeReturnsProfile(t *testing.T) {
	a := account(domain.StatusActive)
	cases := []struct {
		name    string
		enabled bool
	}{
		{"chưa đăng ký", false},
		{"đăng ký dở", false},
		{"đã xác nhận", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grants := map[uuid.UUID][]domain.Grant{a.ID(): {
				{Assignment: domain.Assignment{RoleCode: "owner"}, RoleName: "Chủ shop"},
				{Assignment: domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}}, RoleName: "Nhân viên kho"},
				{Assignment: domain.Assignment{RoleCode: "production", Farms: []string{"farm-01"}}, RoleName: "Điều phối sản xuất"},
			}}
			got, err := newMeWith(meOptions{enabled: map[uuid.UUID]bool{a.ID(): tc.enabled}, grants: grants}, a).Handle(context.Background(), a.ID())
			if err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got.ID != a.ID() || got.Email != "Chu@Minibox.vn" || got.DisplayName != "Chủ shop" || got.Kind != "staff" {
				t.Fatalf("got %+v", got)
			}
			if got.MFAEnabled != tc.enabled {
				t.Fatalf("MFAEnabled = %v, muốn %v", got.MFAEnabled, tc.enabled)
			}
			wantRoles := []query.AssignmentView{
				{RoleCode: "owner", RoleName: "Chủ shop", Farms: []string{}, Warehouses: []string{}},
				{RoleCode: "warehouse", RoleName: "Nhân viên kho", Farms: []string{}, Warehouses: []string{"kho-hn", "kho-hcm"}},
				{RoleCode: "production", RoleName: "Điều phối sản xuất", Farms: []string{"farm-01"}, Warehouses: []string{}},
			}
			if len(got.Roles) != len(wantRoles) {
				t.Fatalf("Roles = %+v, muốn %+v", got.Roles, wantRoles)
			}
			for i := range wantRoles {
				if got.Roles[i].RoleCode != wantRoles[i].RoleCode || got.Roles[i].RoleName != wantRoles[i].RoleName {
					t.Fatalf("Roles[%d] = %+v, muốn %+v", i, got.Roles[i], wantRoles[i])
				}
				if !slices.Equal(got.Roles[i].Farms, wantRoles[i].Farms) || !slices.Equal(got.Roles[i].Warehouses, wantRoles[i].Warehouses) {
					t.Fatalf("Roles[%d] phạm vi = farm %v wh %v, muốn farm %v wh %v", i, got.Roles[i].Farms, got.Roles[i].Warehouses, wantRoles[i].Farms, wantRoles[i].Warehouses)
				}
				if got.Roles[i].Farms == nil || got.Roles[i].Warehouses == nil {
					t.Fatalf("Roles[%d] farms/warehouses nil: %+v", i, got.Roles[i])
				}
			}
		})
	}
}

func TestMeRejectsAccountsThatCannotSignIn(t *testing.T) {
	locked := account(domain.StatusLocked)
	pending := account(domain.StatusPending)
	for name, id := range map[string]uuid.UUID{"bị khóa": locked.ID(), "chưa kích hoạt": pending.ID(), "không tồn tại": uuid.NewV7()} {
		t.Run(name, func(t *testing.T) {
			_, err := newMe(locked, pending).Handle(context.Background(), id)
			var ae *apperr.Error
			if !errors.As(err, &ae) || ae.Code != "unauthorized" || ae.Kind != apperr.Unauthorized {
				t.Fatalf("err = %v, muốn unauthorized", err)
			}
		})
	}
}
