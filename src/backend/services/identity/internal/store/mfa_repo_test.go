package store_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// mustMFARepo tạo MFARepo với khóa cố định cho test.
func mustMFARepo(t *testing.T) (*store.MFARepo, *store.SecretCipher) {
	t.Helper()
	cipher := mustSecretCipher(t, bytes.Repeat([]byte{7}, 32))
	return store.NewMFARepo(cipher), cipher
}

// newTOTPCredential tạo thông tin TOTP chưa xác nhận cho accountID tại now.
func newTOTPCredential(accountID uuid.UUID, secret []byte, now time.Time) *domain.TOTPCredential {
	return domain.NewTOTPCredential(uuid.NewV7(), accountID, secret, now)
}

// TestMFARepoRoundTrip bắt lỗi đọc lại sai secret sau khi mã hóa, hoặc cột
// secret_ciphertext chứa secret gốc. Cũng kiểm tra Confirm + Save được lưu.
func TestMFARepoRoundTrip(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-rt@x.vn")
	now := a.CreatedAt()
	secret := []byte("12345678901234567890")
	cred := newTOTPCredential(a.ID(), secret, now)

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.AddIfAbsent(ctx, cred)
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cột secret_ciphertext không chứa secret gốc.
	var ciphertext []byte
	if err := pool.QueryRow(ctx, `SELECT secret_ciphertext FROM totp_credential WHERE account_id = $1`, a.ID()).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, secret) || bytes.Equal(ciphertext, secret) {
		t.Fatal("secret_ciphertext chứa secret gốc")
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		if got.ID() != cred.ID() || got.AccountID() != a.ID() {
			t.Errorf("ForUpdate id/account = %v/%v, cần %v/%v", got.ID(), got.AccountID(), cred.ID(), a.ID())
		}
		if !bytes.Equal(got.Secret(), secret) {
			t.Errorf("secret đọc lại = %x, cần %x", got.Secret(), secret)
		}
		if !got.CreatedAt().Equal(now) || !got.UpdatedAt().Equal(now) {
			t.Errorf("CreatedAt/UpdatedAt = %v/%v, cần %v", got.CreatedAt(), got.UpdatedAt(), now)
		}
		if got.Confirmed() || got.ConfirmedAt() != nil || got.LastUsedStep() != nil {
			t.Errorf("credential mới phải chưa xác nhận: %+v", got)
		}

		if err := got.Confirm(domain.TOTPCode(secret, now.Unix()/30), now); err != nil {
			return err
		}
		return repo.Save(ctx, got)
	})
	if err != nil {
		t.Fatal(err)
	}

	var saved *domain.TOTPCredential
	var notFoundErr error
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		saved = got
		_, notFoundErr = repo.ForUpdate(ctx, uuid.NewV7())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Confirmed() {
		t.Fatal("sau Save phải Confirmed()")
	}
	if saved.ConfirmedAt() == nil || !saved.ConfirmedAt().Equal(now) {
		t.Errorf("ConfirmedAt = %v, cần %v", saved.ConfirmedAt(), now)
	}
	if saved.LastUsedStep() == nil || *saved.LastUsedStep() != now.Unix()/30 {
		t.Errorf("LastUsedStep = %v, cần %d", saved.LastUsedStep(), now.Unix()/30)
	}
	if !bytes.Equal(saved.Secret(), secret) {
		t.Errorf("secret sau Save = %x, cần %x", saved.Secret(), secret)
	}
	wantKind(t, notFoundErr, apperr.NotFound, "not_found")
}

// TestMFARepoAddIfAbsentKeepsFirst bắt lỗi AddIfAbsent lần hai ghi đè secret đầu.
func TestMFARepoAddIfAbsentKeepsFirst(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-absent@x.vn")
	now := a.CreatedAt()
	first := newTOTPCredential(a.ID(), []byte("12345678901234567890"), now)
	second := newTOTPCredential(a.ID(), []byte("second-secret-20byte"), now)

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := repo.AddIfAbsent(ctx, first); err != nil {
			return err
		}
		return repo.AddIfAbsent(ctx, second)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		if got.ID() != first.ID() {
			t.Errorf("id = %v, cần giữ credential đầu %v", got.ID(), first.ID())
		}
		if !bytes.Equal(got.Secret(), first.Secret()) {
			t.Errorf("secret = %x, cần giữ secret đầu %x", got.Secret(), first.Secret())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMFARepoRecoveryCodes bắt lỗi lưu code_hash là hex của hash nhận vào thay vì
// Digest có khóa, hoặc dùng một mã hai lần vẫn true.
func TestMFARepoRecoveryCodes(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, cipher := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-rec@x.vn")
	now := a.CreatedAt()
	cred := newTOTPCredential(a.ID(), []byte("12345678901234567890"), now)
	_, hashes := domain.NewRecoveryCodes()
	usedAt := now.Add(time.Hour)

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := repo.AddIfAbsent(ctx, cred); err != nil {
			return err
		}
		return repo.ReplaceRecoveryCodes(ctx, a.ID(), hashes, now)
	})
	if err != nil {
		t.Fatal(err)
	}

	// Đủ 10 dòng và code_hash khác hex của hash truyền vào; dòng đầu bằng hex của Digest.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM recovery_code WHERE account_id = $1`, a.ID()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(hashes) {
		t.Fatalf("số mã khôi phục = %d, cần %d", n, len(hashes))
	}
	for i, h := range hashes {
		var m int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM recovery_code WHERE code_hash = $1`, hex.EncodeToString(h)).Scan(&m); err != nil {
			t.Fatal(err)
		}
		if m != 0 {
			t.Errorf("mã %d: code_hash bằng hex của hash nhận vào, phải là Digest", i)
		}
	}
	var stored string
	want := hex.EncodeToString(cipher.Digest(hashes[0], a.ID()))
	if err := pool.QueryRow(ctx, `SELECT code_hash FROM recovery_code WHERE account_id = $1 AND code_hash = $2`, a.ID(), want).Scan(&stored); err != nil {
		t.Fatalf("code_hash phải bằng hex của Digest(hash, accountID): %v", err)
	}
	if stored != want {
		t.Fatalf("code_hash = %s, cần %s", stored, want)
	}

	err = u.Do(ctx, func(ctx context.Context) error {
		ok, err := repo.UseRecoveryCode(ctx, a.ID(), hashes[5], usedAt)
		if err != nil {
			return err
		}
		if !ok {
			t.Error("dùng mã chưa dùng phải trả true")
		}
		ok, err = repo.UseRecoveryCode(ctx, a.ID(), hashes[5], usedAt)
		if err != nil {
			return err
		}
		if ok {
			t.Error("dùng lại cùng mã phải trả false")
		}
		ok, err = repo.UseRecoveryCode(ctx, a.ID(), []byte("khong-ton-tai-hash"), usedAt)
		if err != nil {
			return err
		}
		if ok {
			t.Error("dùng mã lạ phải trả false")
		}
		ok, err = repo.UseRecoveryCode(ctx, uuid.NewV7(), hashes[6], usedAt)
		if err != nil {
			return err
		}
		if ok {
			t.Error("dùng mã của tài khoản khác phải trả false")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Replace thay toàn bộ: mã cũ không còn dùng được, mã mới dùng được.
	_, fresh := domain.NewRecoveryCodes()
	err = u.Do(ctx, func(ctx context.Context) error {
		if err := repo.ReplaceRecoveryCodes(ctx, a.ID(), fresh, usedAt); err != nil {
			return err
		}
		ok, err := repo.UseRecoveryCode(ctx, a.ID(), hashes[6], usedAt)
		if err != nil {
			return err
		}
		if ok {
			t.Error("mã của đợt trước Replace phải trả false")
		}
		ok, err = repo.UseRecoveryCode(ctx, a.ID(), fresh[0], usedAt)
		if err != nil {
			return err
		}
		if !ok {
			t.Error("mã mới sau Replace phải dùng được")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMFARepoRecoveryCodeConcurrentUse bắt lỗi hai transaction cùng dùng một mã
// khôi phục đều nhận true; phải đúng một true.
func TestMFARepoRecoveryCodeConcurrentUse(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-conc@x.vn")
	now := a.CreatedAt()
	cred := newTOTPCredential(a.ID(), []byte("12345678901234567890"), now)
	_, hashes := domain.NewRecoveryCodes()
	usedAt := now.Add(time.Hour)

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := repo.AddIfAbsent(ctx, cred); err != nil {
			return err
		}
		return repo.ReplaceRecoveryCodes(ctx, a.ID(), hashes, now)
	})
	if err != nil {
		t.Fatal(err)
	}

	// Transaction đầu giữ khóa hàng đã đổi tới khi commit; transaction hai phải
	// chờ rồi đọc lại used_at mới nhất, nếu không cả hai có thể cùng nhận true.
	held, release := make(chan struct{}), make(chan struct{})
	first := make(chan bool, 1)
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- u.Do(ctx, func(ctx context.Context) error {
			ok, err := repo.UseRecoveryCode(ctx, a.ID(), hashes[0], usedAt)
			if err != nil {
				return err
			}
			first <- ok
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	second := make(chan bool, 1)
	secondErr := make(chan error, 1)
	go func() {
		var ok bool
		secondErr <- u.Do(ctx, func(ctx context.Context) error {
			var err error
			ok, err = repo.UseRecoveryCode(ctx, a.ID(), hashes[0], usedAt)
			return err
		})
		second <- ok
	}()
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	waitForLockWaiter(t, pool)
	free()

	select {
	case ok := <-first:
		if !ok {
			t.Error("transaction đầu dùng mã phải trả true")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("transaction đầu dùng mã không kết thúc")
	}
	select {
	case ok := <-second:
		if ok {
			t.Error("transaction hai dùng lại cùng mã phải trả false")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("transaction hai dùng mã không kết thúc")
	}
	if err := <-firstErr; err != nil {
		t.Fatal(err)
	}
	if err := <-secondErr; err != nil {
		t.Fatal(err)
	}

	var used int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM recovery_code WHERE account_id = $1 AND used_at IS NOT NULL`, a.ID()).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 1 {
		t.Fatalf("số mã đã dùng = %d, cần 1", used)
	}
}

// TestMFARepoEnabled kiểm tra Enabled: chưa có dòng và chưa xác nhận trả false;
// đã xác nhận trả true; không bị chặn khi transaction khác giữ ForUpdate;
// vẫn trả lời đúng khi secret không giải mã được (không khóa, không giải mã).
func TestMFARepoEnabled(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-enabled@x.vn")
	now := a.CreatedAt()
	secret := []byte("12345678901234567890")
	cred := newTOTPCredential(a.ID(), secret, now)

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.AddIfAbsent(ctx, cred)
	})
	if err != nil {
		t.Fatal(err)
	}

	mustEnabled := func(want bool, msg string) {
		t.Helper()
		err := u.Do(ctx, func(ctx context.Context) error {
			got, err := repo.Enabled(ctx, a.ID())
			if err != nil {
				return err
			}
			if got != want {
				t.Errorf("%s: Enabled = %v, cần %v", msg, got, want)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", msg, err)
		}
	}
	mustEnabled(false, "chưa xác nhận")

	// Tài khoản lạ chưa có dòng nào trả false, không lỗi.
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.Enabled(ctx, uuid.NewV7())
		if err != nil {
			return err
		}
		if got {
			t.Error("tài khoản lạ phải Enabled false")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Transaction khác giữ ForUpdate: Enabled vẫn trả lời ngay, không chờ khóa.
	held, release := make(chan struct{}), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	holderErr := make(chan error, 1)
	go func() {
		holderErr <- u.Do(ctx, func(ctx context.Context) error {
			if _, err := repo.ForUpdate(ctx, a.ID()); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	done := make(chan error, 1)
	go func() {
		done <- u.Do(ctx, func(ctx context.Context) error {
			got, err := repo.Enabled(ctx, a.ID())
			if err != nil {
				return err
			}
			if got {
				t.Error("chưa xác nhận khi giữ ForUpdate phải false")
			}
			return nil
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Enabled khi có ForUpdate: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Enabled bị chặn bởi ForUpdate của transaction khác")
	}
	free()
	if err := <-holderErr; err != nil {
		t.Fatal(err)
	}

	// Xác nhận rồi lưu: Enabled true.
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		code := domain.TOTPCode(secret, got.CreatedAt().Unix()/30)
		if err := got.Confirm(code, now); err != nil {
			return err
		}
		return repo.Save(ctx, got)
	})
	if err != nil {
		t.Fatal(err)
	}
	mustEnabled(true, "đã xác nhận")

	// Secret hỏng (không giải mã được) vẫn trả lời đúng: Enabled không giải mã.
	if _, err := pool.Exec(ctx, `UPDATE totp_credential SET secret_ciphertext = '\xdead' WHERE account_id = $1`, a.ID()); err != nil {
		t.Fatal(err)
	}
	mustEnabled(true, "secret hỏng vẫn true")

	// ForUpdate lúc này phải lỗi giải mã, để test chắc chắn secret thật sự hỏng.
	err = u.Do(ctx, func(ctx context.Context) error {
		_, err := repo.ForUpdate(ctx, a.ID())
		if err == nil {
			t.Error("ForUpdate với secret hỏng phải lỗi")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMFARepoDelete bắt lỗi Delete chỉ xóa một trong hai bảng.
func TestMFARepoDelete(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-del@x.vn")
	now := a.CreatedAt()
	cred := newTOTPCredential(a.ID(), []byte("12345678901234567890"), now)
	_, hashes := domain.NewRecoveryCodes()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		if err := repo.AddIfAbsent(ctx, cred); err != nil {
			return err
		}
		if err := repo.ReplaceRecoveryCodes(ctx, a.ID(), hashes, now); err != nil {
			return err
		}
		return repo.Delete(ctx, a.ID())
	})
	if err != nil {
		t.Fatal(err)
	}

	var notFoundErr error
	var okAfterDelete bool
	err = u.Do(ctx, func(ctx context.Context) error {
		var err error
		_, notFoundErr = repo.ForUpdate(ctx, a.ID())
		okAfterDelete, err = repo.UseRecoveryCode(ctx, a.ID(), hashes[0], now)
		if err != nil {
			return fmt.Errorf("UseRecoveryCode sau Delete: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, notFoundErr, apperr.NotFound, "not_found")
	if okAfterDelete {
		t.Error("mã khôi phục sau Delete phải trả false")
	}

	for table := range map[string]bool{"totp_credential": true, "recovery_code": true} {
		var n int
		q := fmt.Sprintf("SELECT count(*) FROM %s WHERE account_id = $1", table)
		if err := pool.QueryRow(ctx, q, a.ID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s còn %d dòng sau Delete, cần 0", table, n)
		}
	}
}

// TestMFARepoDeleteWaitingForCredentialHolder bắt lỗi Delete xóa recovery_code
// trước khi khóa totp_credential: transaction giữ khóa credential và đã chèn mã
// khôi phục chưa commit; Delete phải chờ khóa credential, commit xong thì xóa
// cả mã vừa tạo, và mã đó không dùng được nữa. Thứ tự cũ để sót mã chưa commit.
func TestMFARepoDeleteWaitingForCredentialHolder(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-del-wait@x.vn")
	now := a.CreatedAt()
	cred := newTOTPCredential(a.ID(), []byte("12345678901234567890"), now)
	_, hashes := domain.NewRecoveryCodes()

	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.AddIfAbsent(ctx, cred)
	})
	if err != nil {
		t.Fatal(err)
	}

	held, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- u.Do(ctx, func(ctx context.Context) error {
			if _, err := repo.ForUpdate(ctx, a.ID()); err != nil {
				return err
			}
			if err := repo.ReplaceRecoveryCodes(ctx, a.ID(), hashes, now); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	deleted := make(chan error, 1)
	go func() {
		deleted <- u.Do(ctx, func(ctx context.Context) error { return repo.Delete(ctx, a.ID()) })
	}()
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	waitForLockWaiter(t, pool)
	free()

	if err := <-first; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-deleted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Delete không kết thúc sau khi transaction giữ khóa commit")
	}

	var notFoundErr2 error
	var okAfterDelete2 bool
	err = u.Do(ctx, func(ctx context.Context) error {
		var err error
		_, notFoundErr2 = repo.ForUpdate(ctx, a.ID())
		okAfterDelete2, err = repo.UseRecoveryCode(ctx, a.ID(), hashes[0], now)
		if err != nil {
			return fmt.Errorf("UseRecoveryCode sau Delete: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, notFoundErr2, apperr.NotFound, "not_found")
	if okAfterDelete2 {
		t.Error("mã khôi phục vừa tạo trước khi Delete phải trả false")
	}

	for table := range map[string]bool{"totp_credential": true, "recovery_code": true} {
		var n int
		q := fmt.Sprintf("SELECT count(*) FROM %s WHERE account_id = $1", table)
		if err := pool.QueryRow(ctx, q, a.ID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s còn %d dòng sau Delete chờ khóa, cần 0", table, n)
		}
	}
}

// TestSecretCipherOpensLegacyCiphertext bắt lỗi đổi định dạng lưu trữ làm
// dữ liệu SecretCipher mã hóa bằng cách cũ không đọc được nữa: bản mã cố định
// bên dưới được tạo bằng nonce thủ công 00..0b, khóa 32 byte toàn 01 và
// accountID cố định; Open bằng API mới (NewGCMWithRandomNonce) phải khôi phục
// đúng secret gốc.
func TestSecretCipherOpensLegacyCiphertext(t *testing.T) {
	c := mustSecretCipher(t, bytes.Repeat([]byte{1}, 32))
	accountID := uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057")
	sealed, err := hex.DecodeString("000102030405060708090a0b8a94a61215c83141c75ad6f6135dfd9599fe523ad80ba13f33fc67f0ada84b27d9690bf2")
	if err != nil {
		t.Fatalf("hex mã cũ không hợp lệ: %v", err)
	}
	got, err := c.Open(sealed, accountID)
	if err != nil {
		t.Fatalf("Open bản mã cũ lỗi: %v", err)
	}
	if want := []byte("12345678901234567890"); !bytes.Equal(got, want) {
		t.Fatalf("Open bản mã cũ = %q, cần %q", got, want)
	}
	if _, err := c.Open(sealed, uuid.NewV7()); err == nil {
		t.Fatal("Open bản mã cũ bằng accountID khác phải lỗi")
	}
}
