package query_test

import (
	"context"
	"errors"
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

// fakeMFA là stub MFARepository cho test: các method ghi không dùng ở đây.
type fakeMFA struct {
	creds map[uuid.UUID]*domain.TOTPCredential
}

func (r fakeMFA) ForUpdate(_ context.Context, id uuid.UUID) (*domain.TOTPCredential, error) {
	if c, ok := r.creds[id]; ok {
		return c, nil
	}
	return nil, apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
}

// AddIfAbsent không dùng trong test Me.
func (r fakeMFA) AddIfAbsent(_ context.Context, _ *domain.TOTPCredential) error { return nil }

// Save không dùng trong test Me.
func (r fakeMFA) Save(_ context.Context, _ *domain.TOTPCredential) error { return nil }

// ReplaceRecoveryCodes không dùng trong test Me.
func (r fakeMFA) ReplaceRecoveryCodes(_ context.Context, _ uuid.UUID, _ [][]byte, _ time.Time) error {
	return nil
}

// UseRecoveryCode không dùng trong test Me.
func (r fakeMFA) UseRecoveryCode(_ context.Context, _ uuid.UUID, _ []byte, _ time.Time) (bool, error) {
	return false, nil
}

// Delete không dùng trong test Me.
func (r fakeMFA) Delete(_ context.Context, _ uuid.UUID) error { return nil }

// fakeAssignments là stub AssignmentRepository cho test.
type fakeAssignments struct {
	grants map[uuid.UUID][]domain.Grant
}

func (r fakeAssignments) Grants(_ context.Context, id uuid.UUID) ([]domain.Grant, error) {
	return r.grants[id], nil
}

// Replace không dùng trong test Me.
func (r fakeAssignments) Replace(_ context.Context, _ uuid.UUID, _ []domain.Assignment, _ time.Time) error {
	return nil
}

// ActiveOwners không dùng trong test Me.
func (r fakeAssignments) ActiveOwners(_ context.Context) (int, error) { return 0, nil }

// meOptions giữ credential và phân công giả cho từng tài khoản.
type meOptions struct {
	creds  map[uuid.UUID]*domain.TOTPCredential
	grants map[uuid.UUID][]domain.Grant
}

func newMeWith(opts meOptions, accounts ...*domain.Account) *query.Me {
	repo := fakeAccounts{byID: map[uuid.UUID]*domain.Account{}}
	for _, a := range accounts {
		repo.byID[a.ID()] = a
	}
	return query.NewMe(directTx{}, repo, fakeMFA{creds: opts.creds}, fakeAssignments{grants: opts.grants})
}

func newMe(accounts ...*domain.Account) *query.Me {
	return newMeWith(meOptions{}, accounts...)
}

// cred tạo credential chưa xác nhận hoặc đã xác nhận cho accountID.
func cred(accountID uuid.UUID, confirmed bool) *domain.TOTPCredential {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	secret := []byte("12345678901234567890")
	if !confirmed {
		return domain.NewTOTPCredential(uuid.NewV7(), accountID, secret, now)
	}
	return domain.RestoreTOTPCredential(uuid.NewV7(), accountID, secret, &now, nil, now, now)
}

func account(status domain.AccountStatus) *domain.Account {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	return domain.RestoreAccount(uuid.NewV7(), domain.KindStaff, "Chu@Minibox.vn", "chu@minibox.vn", nil,
		"Chủ shop", "cur$x", status, 1, now, now)
}

// TestMeReturnsProfile kiểm tra hồ sơ kèm trạng thái MFA và phân công.
// Chưa đăng ký và đăng ký dở đều false; đã xác nhận thì true; Roles kèm phạm vi.
func TestMeReturnsProfile(t *testing.T) {
	cases := []struct {
		name       string
		credential *domain.TOTPCredential
		wantMFA    bool
	}{
		{"chưa đăng ký", nil, false},
	}
	a := account(domain.StatusActive)
	for _, tc := range append(cases, struct {
		name       string
		credential *domain.TOTPCredential
		wantMFA    bool
	}{"đăng ký dở", cred(a.ID(), false), false}, struct {
		name       string
		credential *domain.TOTPCredential
		wantMFA    bool
	}{"đã xác nhận", cred(a.ID(), true), true}) {
		t.Run(tc.name, func(t *testing.T) {
			var creds map[uuid.UUID]*domain.TOTPCredential
			if tc.credential != nil {
				creds = map[uuid.UUID]*domain.TOTPCredential{a.ID(): tc.credential}
			}
			grants := map[uuid.UUID][]domain.Grant{a.ID(): {
				{Assignment: domain.Assignment{RoleCode: "owner"}, RoleName: "Chủ shop"},
				{Assignment: domain.Assignment{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}}, RoleName: "Nhân viên kho"},
			}}
			got, err := newMeWith(meOptions{creds: creds, grants: grants}, a).Handle(context.Background(), a.ID())
			if err != nil {
				t.Fatalf("Handle: %v", err)
			}
			if got.ID != a.ID() || got.Email != "Chu@Minibox.vn" || got.DisplayName != "Chủ shop" || got.Kind != "staff" {
				t.Fatalf("got %+v", got)
			}
			if got.MFAEnabled != tc.wantMFA {
				t.Fatalf("MFAEnabled = %v, muốn %v", got.MFAEnabled, tc.wantMFA)
			}
			wantRoles := []query.AssignmentView{
				{RoleCode: "owner", RoleName: "Chủ shop", Farms: []string{}, Warehouses: []string{}},
				{RoleCode: "warehouse", RoleName: "Nhân viên kho", Farms: []string{}, Warehouses: []string{"kho-hn", "kho-hcm"}},
			}
			if len(got.Roles) != len(wantRoles) {
				t.Fatalf("Roles = %+v, muốn %+v", got.Roles, wantRoles)
			}
			for i := range wantRoles {
				if got.Roles[i].RoleCode != wantRoles[i].RoleCode || got.Roles[i].RoleName != wantRoles[i].RoleName ||
					len(got.Roles[i].Farms) != len(wantRoles[i].Farms) || len(got.Roles[i].Warehouses) != len(wantRoles[i].Warehouses) {
					t.Fatalf("Roles[%d] = %+v, muốn %+v", i, got.Roles[i], wantRoles[i])
				}
				for j, code := range wantRoles[i].Warehouses {
					if got.Roles[i].Warehouses[j] != code {
						t.Fatalf("Roles[%d].Warehouses = %v, muốn %v", i, got.Roles[i].Warehouses, wantRoles[i].Warehouses)
					}
				}
			}
			// Roles nil từ Grants phải thành rỗng (nếu có); farms/warehouses nil thành rỗng.
			if got.Roles[0].Farms == nil || got.Roles[0].Warehouses == nil {
				t.Fatalf("Roles[0] farms/warehouses nil: %+v", got.Roles[0])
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
