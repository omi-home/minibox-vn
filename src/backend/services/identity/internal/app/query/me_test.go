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

func newMe(accounts ...*domain.Account) *query.Me {
	repo := fakeAccounts{byID: map[uuid.UUID]*domain.Account{}}
	for _, a := range accounts {
		repo.byID[a.ID()] = a
	}
	return query.NewMe(directTx{}, repo)
}

func account(status domain.AccountStatus) *domain.Account {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	return domain.RestoreAccount(uuid.NewV7(), domain.KindStaff, "Chu@Minibox.vn", "chu@minibox.vn", nil,
		"Chủ shop", "cur$x", status, 1, now, now)
}

func TestMeReturnsProfile(t *testing.T) {
	a := account(domain.StatusActive)
	got, err := newMe(a).Handle(context.Background(), a.ID())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	want := query.MeOutput{ID: a.ID(), Email: "Chu@Minibox.vn", DisplayName: "Chủ shop", Kind: "staff"}
	if got != want {
		t.Fatalf("got %+v, muốn %+v", got, want)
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
