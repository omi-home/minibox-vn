package command_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"io/fs"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/apperr"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// enrollEnv gom các phụ thuộc thật của EnrollMFA trên một database đã migrate,
// dùng pool của role identity_app như wiring thật.
type enrollEnv struct {
	pool     *pgxpool.Pool
	u        *uow.UnitOfWork
	accounts *store.AccountRepo
	mfa      *store.MFARepo
	clock    *fakeClock
	enroll   *command.EnrollMFA
}

func newEnrollEnv(t *testing.T) *enrollEnv {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	u := uow.New(pool)
	clock := &fakeClock{now: time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)}
	cipher, err := store.NewSecretCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	accounts := store.NewAccountRepo(pool)
	mfaRepo := store.NewMFARepo(cipher)
	return &enrollEnv{
		pool: pool, u: u, accounts: accounts, mfa: mfaRepo, clock: clock,
		enroll: command.NewEnrollMFA(u, accounts, mfaRepo, clock),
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

func wantEnrollCode(t *testing.T, err error, kind apperr.Kind, code string) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != kind || ae.Code != code {
		t.Fatalf("cần lỗi kind=%d code=%s, nhận %v", kind, code, err)
	}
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
	if first.Secret == "" || first.URI == "" {
		t.Fatalf("Secret/URI rỗng: %+v", first)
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
	// Xác nhận bằng mã đúng ở thời điểm fixedClock.
	if err := cred.Confirm(domain.TOTPCode(secret, e.clock.Now().Unix()/30), e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return e.mfa.Save(ctx, cred)
	}); err != nil {
		t.Fatal(err)
	}

	_, err := e.enroll.Handle(ctx, a.ID())
	wantEnrollCode(t, err, apperr.Conflict, "mfa_already_enabled")
	// Lỗi phải là đúng domain.ErrMFAAlreadyEnabled, không phải một Conflict tự chế.
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Code == "mfa_already_enabled" && ae.Detail != domain.ErrMFAAlreadyEnabled.Detail {
		t.Fatalf("Detail = %q, muốn %q", ae.Detail, domain.ErrMFAAlreadyEnabled.Detail)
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
			wantEnrollCode(t, err, apperr.Unauthorized, "unauthorized")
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
	wantEnrollCode(t, err, apperr.Unauthorized, "unauthorized")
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
	<-held

	var once sync.Once
	release := func() { once.Do(func() { close(unlock); <-doneSignal }) }
	t.Cleanup(release)

	// Enroll bắt đầu sau held; pg_stat_activity xác nhận nó đang chờ khóa.
	enrollDone := make(chan error, 1)
	go func() {
		_, err := e.enroll.Handle(ctx, a.ID())
		enrollDone <- err
	}()
	e.waitLockWaiter(t)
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
		wantEnrollCode(t, err, apperr.Unauthorized, "unauthorized")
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
func (e *enrollEnv) waitLockWaiter(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("không có transaction enforce nào chờ khóa")
}
