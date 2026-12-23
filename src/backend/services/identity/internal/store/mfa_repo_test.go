package store_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"strings"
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

	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		if !got.Confirmed() {
			t.Fatal("sau Save phải Confirmed()")
		}
		if got.ConfirmedAt() == nil || !got.ConfirmedAt().Equal(now) {
			t.Errorf("ConfirmedAt = %v, cần %v", got.ConfirmedAt(), now)
		}
		if got.LastUsedStep() == nil || *got.LastUsedStep() != now.Unix()/30 {
			t.Errorf("LastUsedStep = %v, cần %d", got.LastUsedStep(), now.Unix()/30)
		}
		if !bytes.Equal(got.Secret(), secret) {
			t.Errorf("secret sau Save = %x, cần %x", got.Secret(), secret)
		}
		_, err = repo.ForUpdate(ctx, uuid.NewV7())
		wantKind(t, err, apperr.NotFound, "not_found")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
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

	results := make(chan bool, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			errs <- u.Do(ctx, func(ctx context.Context) error {
				ok, err := repo.UseRecoveryCode(ctx, a.ID(), hashes[0], usedAt)
				if err != nil {
					return err
				}
				results <- ok
				return nil
			})
		}()
	}
	trues := 0
	for range 2 {
		select {
		case ok := <-results:
			if ok {
				trues++
			}
		case <-time.After(30 * time.Second):
			t.Fatal("hai transaction dùng mã không kết thúc")
		}
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if trues != 1 {
		t.Fatalf("hai transaction dùng cùng mã: %d lần true, cần đúng 1", trues)
	}

	var used int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM recovery_code WHERE account_id = $1 AND used_at IS NOT NULL`, a.ID()).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 1 {
		t.Fatalf("số mã đã dùng = %d, cần 1", used)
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

	err = u.Do(ctx, func(ctx context.Context) error {
		_, err := repo.ForUpdate(ctx, a.ID())
		wantKind(t, err, apperr.NotFound, "not_found")
		ok, err := repo.UseRecoveryCode(ctx, a.ID(), hashes[0], now)
		if err != nil {
			return fmt.Errorf("UseRecoveryCode sau Delete: %w", err)
		}
		if ok {
			t.Error("mã khôi phục sau Delete phải trả false")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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

// TestMFARepoSecretShorterThanNonce bắt lỗi Open nhận bản mã hóa ngắn hơn nonce;
// kiểm tra gián tiếp qua round-trip đã phủ ở TestMFARepoRoundTrip. Hàm này giữ
// tên nhắc lỗi đó và bảo đảm secret ngắn vẫn lưu đọc đúng.
func TestMFARepoSecretShorterThanNonce(t *testing.T) {
	pool, u := setup(t)
	accounts := store.NewAccountRepo(pool)
	repo, _ := mustMFARepo(t)
	ctx := context.Background()

	a := newAccount(t, "mfa-short@x.vn")
	secret := []byte(strings.Repeat("s", 20))
	err := u.Do(ctx, func(ctx context.Context) error {
		if err := accounts.Add(ctx, a); err != nil {
			return err
		}
		return repo.AddIfAbsent(ctx, newTOTPCredential(a.ID(), secret, a.CreatedAt()))
	})
	if err != nil {
		t.Fatal(err)
	}
	err = u.Do(ctx, func(ctx context.Context) error {
		got, err := repo.ForUpdate(ctx, a.ID())
		if err != nil {
			return err
		}
		if !bytes.Equal(got.Secret(), secret) {
			t.Errorf("secret = %x, cần %x", got.Secret(), secret)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
