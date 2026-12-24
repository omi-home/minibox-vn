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

const strongPassword = "ngựa-vằn-ăn-cỏ-2026"

func TestCreateOwnerCreatesPendingStaff(t *testing.T) {
	e := setup(t)
	e.createOwner(t, " Chu@Minibox.VN ")
	var a *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind() != domain.KindStaff || a.Status() != domain.StatusPending || a.DisplayName() != "Chủ shop" ||
		a.Email() != "Chu@Minibox.VN" || a.PasswordHash() != "" {
		t.Fatalf("tài khoản = %+v", a)
	}
	e.wantOwnerGrant(t, "chu@minibox.vn")
}

func TestCreateOwnerRejectsInvalidEmail(t *testing.T) {
	e := setup(t)
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khong-co-a-cong", DisplayName: "X"})
	wantCode(t, err, "email_invalid")
	if n := e.countStaff(t); n != 0 {
		t.Fatalf("staff = %d, muốn 0", n)
	}
}

func TestCreateOwnerRerunSameEmailReplacesLink(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	oldToken := e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(time.Minute)
	newToken := e.createOwner(t, "CHU@minibox.vn")
	if newToken == oldToken {
		t.Fatal("chạy lại phải cấp link mới")
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
	// Chạy lại khi còn pending không tạo phân công trùng: vẫn đúng một owner.
	e.wantOwnerGrant(t, "chu@minibox.vn")
	err := e.activate.Handle(ctx, command.ActivateInput{Token: oldToken, Password: strongPassword})
	wantCode(t, err, "activation_link_invalid")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: newToken, Password: strongPassword}); err != nil {
		t.Fatalf("link mới phải dùng được: %v", err)
	}
}

func TestCreateOwnerOtherEmailIsRejected(t *testing.T) {
	e := setup(t)
	e.createOwner(t, "chu@minibox.vn")
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khac@minibox.vn", DisplayName: "Khác"})
	wantCode(t, err, "owner_exists")
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
}

func TestCreateOwnerAfterActivationIsRejected(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := e.createOwner(t, "chu@minibox.vn")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	_, err := e.create.Handle(ctx, command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
	wantCode(t, err, "owner_exists")
}

func TestCreateOwnerConcurrentDifferentEmailsCreatesOne(t *testing.T) {
	e := setup(t)
	emails := []string{"mot@minibox.vn", "hai@minibox.vn"}
	errs := make([]error, len(emails))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, email := range emails {
		wg.Go(func() {
			<-start
			_, errs[i] = e.create.Handle(context.Background(), command.CreateOwnerInput{Email: email, DisplayName: "X"})
		})
	}
	close(start)
	wg.Wait()
	ok, exists := 0, 0
	for _, err := range errs {
		var ae *apperr.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ae) && ae.Code == "owner_exists":
			exists++
		default:
			t.Fatalf("lỗi không mong đợi: %v", err)
		}
	}
	if ok != 1 || exists != 1 {
		t.Fatalf("thành công %d, owner_exists %d; muốn 1 và 1", ok, exists)
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
}
