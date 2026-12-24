package command_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"sync"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// enrollEnv gom các phụ thuộc thật của EnrollMFA trên một database đã migrate,
// dùng pool của role identity_app như wiring thật.
// enrollEnv gom các phụ thuộc thật của EnrollMFA trên setup(t), thêm cipher, MFARepo và EnrollMFA.
type enrollEnv struct {
	*env
	u      *uow.UnitOfWork
	mfa    *store.MFARepo
	enroll *command.EnrollMFA
}

func newEnrollEnv(t *testing.T) *enrollEnv {
	t.Helper()
	e := setup(t)
	cipher, err := store.NewSecretCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	mfaRepo := store.NewMFARepo(cipher)
	return &enrollEnv{
		env: e, u: e.tx, mfa: mfaRepo,
		enroll: command.NewEnrollMFA(e.tx, e.accounts, mfaRepo, e.clock),
	}
}

// addAccount thêm tài khoản ở trạng thái status với mật khẩu passwordHash,
// và trả chính tài khoản đó.
func (e *enrollEnv) addAccount(t *testing.T, status domain.AccountStatus, passwordHash string) *domain.Account {
	t.Helper()
	now := e.clock.Now()
	id := uuid.NewV7()
	email := id.String() + "@x.vn"
	a := domain.RestoreAccount(id, domain.KindStaff, email, email, nil,
		"Tên", passwordHash, status, 1, now, now)
	if err := e.u.Do(context.Background(), func(ctx context.Context) error {
		return e.accounts.Add(ctx, a)
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

// decodeSecret giải Base32 không đệm của EnrollMFAOutput.Secret.
func decodeSecret(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		t.Fatalf("Secret %q không phải Base32 không đệm: %v", s, err)
	}
	return b
}

func TestEnrollMFATwiceReturnsSameSecret(t *testing.T) {
	e := newEnrollEnv(t)
	ctx := context.Background()
	a := e.addAccount(t, domain.StatusActive, "hash-mat-khau")

	first, err := e.enroll.Handle(ctx, a.ID())
	if err != nil {
		t.Fatalf("Enroll lần một: %v", err)
	}
	if first.Secret == "" {
		t.Fatalf("Secret rỗng: %+v", first)
	}
	if first.URI == "" {
		t.Fatalf("URI rỗng: %+v", first)
	}
	secret1 := decodeSecret(t, first.Secret)
	if len(secret1) != 20 {
		t.Fatalf("secret giải được %d byte, muốn 20: %q", len(secret1), first.Secret)
	}
	if got := domain.TOTPURI(secret1, a.Email()); got != first.URI {
		t.Fatalf("URI = %q, muốn %q", first.URI, got)
	}

	second, err := e.enroll.Handle(ctx, a.ID())
	if err != nil {
		t.Fatalf("Enroll lần hai: %v", err)
	}
	if second.Secret != first.Secret {
		t.Fatalf("hai lần trả secret khác nhau: %q vs %q", first.Secret, second.Secret)
	}
	if second.URI != first.URI {
		t.Fatalf("hai lần trả URI khác nhau: %q vs %q", first.URI, second.URI)
	}
	secret2 := decodeSecret(t, second.Secret)
	if len(secret2) != 20 {
		t.Fatalf("secret lần hai giải được %d byte, muốn 20: %q", len(secret2), second.Secret)
	}
	if !bytes.Equal(secret2, secret1) {
		t.Fatal("secret giải được của hai lần enroll khác nhau")
	}
}

func TestEnrollMFAConcurrentReturnsSameSecret(t *testing.T) {
	e := newEnrollEnv(t)
	ctx := context.Background()
	a := e.addAccount(t, domain.StatusActive, "hash-mat-khau")

	const n = 10
	outs := make([]command.EnrollMFAOutput, n)
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			outs[i], errs[i] = e.enroll.Handle(ctx, a.ID())
		})
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Enroll song song lần %d: %v", i, err)
		}
	}
	for i := 1; i < n; i++ {
		if outs[i].Secret != outs[0].Secret || outs[i].URI != outs[0].URI {
			t.Fatalf("lần %d trả secret/URI khác lần đầu: %+v vs %+v", i, outs[i], outs[0])
		}
	}
	secret := decodeSecret(t, outs[0].Secret)
	if got := domain.TOTPURI(secret, a.Email()); got != outs[0].URI {
		t.Fatalf("URI = %q, muốn %q", outs[0].URI, got)
	}
}

func TestEnrollMFAAlreadyConfirmedIsRejected(t *testing.T) {
	e := newEnrollEnv(t)
	ctx := context.Background()
	a := e.addAccount(t, domain.StatusActive, "hash-mat-khau")

	// Credential đã xác nhận trước bằng mã đúng; enroll lần sau phải bị từ chối.
	secret := domain.NewTOTPSecret()
	cred := domain.NewTOTPCredential(uuid.NewV7(), a.ID(), secret, e.clock.Now())
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return e.mfa.AddIfAbsent(ctx, cred)
	}); err != nil {
		t.Fatal(err)
	}
	// Xác nhận bằng mã đúng ở thời điểm e.clock.
	if err := cred.Confirm(domain.TOTPCode(secret, e.clock.Now().Unix()/30), e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return e.mfa.Save(ctx, cred)
	}); err != nil {
		t.Fatal(err)
	}

	_, err := e.enroll.Handle(ctx, a.ID())
	if !errors.Is(err, domain.ErrMFAAlreadyEnabled) {
		t.Fatalf("err = %v, muốn domain.ErrMFAAlreadyEnabled", err)
	}
	// Credential đã xác nhận phải giữ nguyên sau lần enroll bị từ chối.
	var stored *domain.TOTPCredential
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		var err error
		stored, err = e.mfa.ForUpdate(ctx, a.ID())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if stored == nil || !stored.Confirmed() {
		t.Fatalf("credential sau enroll bị từ chối = %+v, muốn vẫn đã xác nhận", stored)
	}
	if !bytes.Equal(stored.Secret(), secret) {
		t.Fatal("secret của credential đã đổi sau enroll bị từ chối")
	}
	if stored.ConfirmedAt() == nil || !stored.ConfirmedAt().Equal(e.clock.Now()) {
		t.Fatalf("ConfirmedAt = %v, muốn %v", stored.ConfirmedAt(), e.clock.Now())
	}
}

func TestEnrollMFAAccountCannotSignInIsRejected(t *testing.T) {
	e := newEnrollEnv(t)
	ctx := context.Background()

	cases := []struct {
		name   string
		status domain.AccountStatus
		hash   string
	}{
		{"chưa kích hoạt", domain.StatusPending, ""},
		{"bị khóa", domain.StatusLocked, "hash-mat-khau"},
		{"active nhưng chưa có mật khẩu", domain.StatusActive, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := e.addAccount(t, tc.status, tc.hash)
			_, err := e.enroll.Handle(ctx, a.ID())
			wantErr(t, err, apperr.Unauthorized, "unauthorized")
			// Không được tạo credential cho tài khoản không đăng nhập được.
			err = e.u.Do(ctx, func(ctx context.Context) error {
				_, err := e.mfa.ForUpdate(ctx, a.ID())
				return err
			})
			var ae *apperr.Error
			if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
				t.Fatalf("credential phải không tồn tại, nhận %v", err)
			}
		})
	}

	// Tài khoản không tồn tại cũng unauthorized, như Me.
	_, err := e.enroll.Handle(ctx, uuid.NewV7())
	wantErr(t, err, apperr.Unauthorized, "unauthorized")
}

// TestEnrollMFAResetWhileWaitingLock kiểm F-57: enroll chờ khóa dòng tài khoản,
// trong lúc transaction giữ khóa ResetAccess và commit; enroll lấy được khóa phải
// thấy trạng thái đã reset, trả unauthorized và không tạo totp_credential.
func TestEnrollMFAResetWhileWaitingLock(t *testing.T) {
	e := newEnrollEnv(t)
	ctx := context.Background()
	a := e.addAccount(t, domain.StatusActive, "hash-mat-khau")

	// Transaction giữ khóa làm ForUpdate rồi ResetAccess + Update, báo held và chờ
	// release để enroll xếp hàng chờ khóa trước khi nó commit.
	held, unlock, doneSignal := make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(doneSignal)
		done <- e.u.Do(ctx, func(ctx context.Context) error {
			acc, err := e.accounts.ForUpdate(ctx, a.ID())
			if err != nil {
				return err
			}
			if err := acc.ResetAccess(e.clock.Now()); err != nil {
				return err
			}
			if err := e.accounts.Update(ctx, acc); err != nil {
				return err
			}
			close(held)
			<-unlock
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatal(err)
	}

	var once sync.Once
	release := func() { once.Do(func() { close(unlock); <-doneSignal }) }
	t.Cleanup(release)

	// Enroll bắt đầu sau held; pg_stat_activity xác nhận nó đang chờ khóa.
	enrollDone := make(chan error, 1)
	go func() {
		_, err := e.enroll.Handle(ctx, a.ID())
		enrollDone <- err
	}()
	waitLockWaiter(t, e.pool)
	select {
	case err := <-enrollDone:
		t.Fatalf("Enroll không được hoàn thành khi đang chờ khóa dòng: %v", err)
	default:
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-enrollDone:
		wantErr(t, err, apperr.Unauthorized, "unauthorized")
	case <-time.After(10 * time.Second):
		t.Fatal("Enroll không kết thúc sau khi khóa được thả")
	}

	// Không có dòng totp_credential nào được tạo.
	err := e.u.Do(ctx, func(ctx context.Context) error {
		_, err := e.mfa.ForUpdate(ctx, a.ID())
		return err
	})
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
		t.Fatalf("credential phải không tồn tại, nhận %v", err)
	}
}

// waitLockWaiter chờ đến khi có một kết nối của database này đang chờ khóa hàng,
// như waitForLockWaiter trong store/session_repo_test.go.
