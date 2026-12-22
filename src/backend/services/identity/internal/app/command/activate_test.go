package command_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
)

func (e *env) owner(t *testing.T, email string) *domain.Account {
	t.Helper()
	var a *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, email)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestActivateSetsPassword(t *testing.T) {
	e := setup(t)
	token := e.createOwner(t, "chu@minibox.vn")
	if err := e.activate.Handle(context.Background(), command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	a := e.owner(t, "chu@minibox.vn")
	if a.Status() != domain.StatusActive || !a.CanSignIn() {
		t.Fatalf("trạng thái = %s, muốn active", a.Status())
	}
	ok, _, err := e.hasher.Verify(context.Background(), a.PasswordHash(), strongPassword)
	if err != nil || !ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
}

func TestActivateTwiceIsInvalid(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := e.createOwner(t, "chu@minibox.vn")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword + "x"})
	wantCode(t, err, "activation_link_invalid")
}

func TestActivateUnknownTokenIsInvalid(t *testing.T) {
	e := setup(t)
	e.createOwner(t, "chu@minibox.vn")
	err := e.activate.Handle(context.Background(), command.ActivateInput{Token: "khong-ton-tai", Password: strongPassword})
	wantCode(t, err, "activation_link_invalid")
}

func TestActivateExpiredTokenIsInvalid(t *testing.T) {
	e := setup(t)
	token := e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(domain.ActivationTTL)
	err := e.activate.Handle(context.Background(), command.ActivateInput{Token: token, Password: strongPassword})
	wantCode(t, err, "activation_link_invalid")
	if a := e.owner(t, "chu@minibox.vn"); a.Status() != domain.StatusPending {
		t.Fatalf("trạng thái = %s, muốn pending", a.Status())
	}
}

func TestActivateWeakPasswordKeepsLinkUsable(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := e.createOwner(t, "chu@minibox.vn")
	for _, c := range []struct{ password, code string }{
		{"ngan", "password_too_short"},
		{"password123", "password_too_common"},
	} {
		err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: c.password})
		wantCode(t, err, c.code)
	}
	if a := e.owner(t, "chu@minibox.vn"); a.Status() != domain.StatusPending {
		t.Fatalf("trạng thái = %s, muốn pending", a.Status())
	}
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatalf("link phải còn dùng được: %v", err)
	}
}

func TestActivateConcurrentOnlyOneSucceeds(t *testing.T) {
	e := setup(t)
	token := e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(time.Minute)
	const n = 10
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = e.activate.Handle(context.Background(), command.ActivateInput{Token: token, Password: strongPassword})
		})
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, err := range errs {
		var ae *apperr.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ae) && ae.Code == "activation_link_invalid":
		default:
			t.Fatalf("lỗi không mong đợi: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("thành công %d lần, muốn đúng 1", ok)
	}
	if a := e.owner(t, "chu@minibox.vn"); a.Status() != domain.StatusActive || a.Version() != 2 {
		t.Fatalf("tài khoản: trạng thái %s, version %d; muốn active, 2", a.Status(), a.Version())
	}
}
