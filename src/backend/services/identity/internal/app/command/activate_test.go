package command_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"minibox/internal/testwait"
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

// holdOwnerLock giữ khóa tạo chủ shop trong một transaction riêng đến khi gọi hàm release trả về.
func (e *env) holdOwnerLock(t *testing.T) (release func()) {
	t.Helper()
	locked, unlock, done := make(chan error, 1), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = e.tx.Do(context.Background(), func(ctx context.Context) error {
			err := e.accounts.LockOwnerCreation(ctx)
			locked <- err
			if err == nil {
				<-unlock
			}
			return err
		})
	}()
	if err := <-locked; err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() { once.Do(func() { close(unlock); <-done }) }
	t.Cleanup(release)
	return release
}

// waitLockWaiters chờ đến khi có đúng n transaction đang chờ khóa advisory trong database này.
// Nó dừng ngay khi finished đóng (use case chạy xong mà không chờ khóa) hoặc hết 10 giây.
// Đồng bộ thật nằm ở pg_locks; Poll chỉ là nhịp hỏi.
func (e *env) waitLockWaiters(t *testing.T, n int, finished <-chan struct{}) {
	t.Helper()
	var waiting int
	stop := testwait.Poll(10*time.Second, 5*time.Millisecond, func() bool {
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_locks
			WHERE locktype = 'advisory' AND NOT granted
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting); err != nil {
			t.Errorf("%v", err)
			return true
		}
		if waiting == n {
			return true
		}
		select {
		case <-finished:
			return true
		default:
		}
		return false
	})
	if waiting == n {
		return
	}
	select {
	case <-finished:
		t.Fatal("use case đã chạy xong mà không chờ khóa tạo chủ shop")
	default:
	}
	if !stop {
		t.Fatalf("chờ %d transaction xếp hàng ở khóa, đang có %d", n, waiting)
	}
}

// activeWithUnusedToken đếm token chưa dùng của tài khoản đã active; luôn phải bằng 0.
func (e *env) activeWithUnusedToken(t *testing.T) int {
	t.Helper()
	var n int
	err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM activation_token t
		JOIN account a ON a.id = t.account_id WHERE a.status = 'active' AND t.used_at IS NULL`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestActivateAndRerunCreateOwnerAreSerialized(t *testing.T) {
	for _, activateFirst := range []bool{true, false} {
		name := "create_owner_trước"
		if activateFirst {
			name = "activate_trước"
		}
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			ctx := context.Background()
			oldToken := e.createOwner(t, "chu@minibox.vn")
			release := e.holdOwnerLock(t)

			var activateErr, createErr error
			var created command.CreateOwnerOutput
			activateDone, createDone := make(chan struct{}), make(chan struct{})
			runActivate := func() {
				defer close(activateDone)
				activateErr = e.activate.Handle(ctx, command.ActivateInput{Token: oldToken, Password: strongPassword})
			}
			runCreate := func() {
				defer close(createDone)
				created, createErr = e.create.Handle(ctx, command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
			}
			// PostgreSQL cấp khóa cho các transaction chờ theo thứ tự xếp hàng.
			if activateFirst {
				go runActivate()
				e.waitLockWaiters(t, 1, activateDone)
				go runCreate()
				e.waitLockWaiters(t, 2, createDone)
			} else {
				go runCreate()
				e.waitLockWaiters(t, 1, createDone)
				go runActivate()
				e.waitLockWaiters(t, 2, activateDone)
			}
			release()
			<-activateDone
			<-createDone

			if n := e.activeWithUnusedToken(t); n != 0 {
				t.Fatalf("có %d token chưa dùng của tài khoản đã active", n)
			}
			if activateFirst {
				if activateErr != nil {
					t.Fatalf("Activate: %v", activateErr)
				}
				wantCode(t, createErr, "owner_exists")
				return
			}
			if createErr != nil {
				t.Fatalf("CreateOwner: %v", createErr)
			}
			wantCode(t, activateErr, "activation_link_invalid")
			if err := e.activate.Handle(ctx, command.ActivateInput{Token: created.ActivationToken, Password: strongPassword}); err != nil {
				t.Fatalf("link mới phải dùng được: %v", err)
			}
		})
	}
}
