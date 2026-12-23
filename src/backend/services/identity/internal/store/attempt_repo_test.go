package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"

	"uuid"
)

// pool chứa attempt_limit; setup của account_repo_test đã dựng DB đã migrate.
func attemptSetup(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork) {
	t.Helper()
	return setup(t)
}

func attemptDo(t *testing.T, u *uow.UnitOfWork, fn func(ctx context.Context) error) {
	t.Helper()
	ctx := context.Background()
	if err := u.Do(ctx, fn); err != nil {
		t.Fatal(err)
	}
}

// đếmBigint trả giá trị phụ trợ cho test bảng attempt_limit.
func đếmBigint(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wantTooMany(t *testing.T, err error, maxWait time.Duration) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "too_many_attempts" {
		t.Fatalf("cần too_many_attempts, nhận %v", err)
	}
	if ae.RetryAfter <= 0 || ae.RetryAfter > maxWait {
		t.Fatalf("RetryAfter = %v, cần trong (0, %v]", ae.RetryAfter, maxWait)
	}
}

// failNTimes ghi n lần Fail đơn lẻ trong các transaction riêng.
func failNTimes(t *testing.T, u *uow.UnitOfWork, lim app.AttemptLimiter, now time.Time, n int, subjects ...app.AttemptSubject) {
	t.Helper()
	for i := 0; i < n; i++ {
		attemptDo(t, u, func(ctx context.Context) error { return lim.Fail(ctx, now, subjects...) })
	}
}

func TestAttemptCheckAndLock(t *testing.T) {
	_, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	subj := app.PasswordSubject("chu@minibox.vn")

	// Chưa có lần sai: Check đạt.
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, now, subj); err != nil {
			t.Errorf("Check trước 5 lần sai: %v", err)
			return err
		}
		return nil
	})
	failNTimes(t, u, lim, now, 5, subj)
	// Đạt ngưỡng 5: bị khóa, RetryAfter ≤ 1 phút.
	attemptDo(t, u, func(ctx context.Context) error {
		wantTooMany(t, lim.Check(ctx, now, subj), time.Minute)
		return nil
	})
	// Hết hạn khóa: Check đạt dù vẫn trong cửa sổ một giờ.
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, now.Add(2*time.Minute), subj); err != nil {
			t.Errorf("Check sau hết khóa: %v", err)
			return err
		}
		return nil
	})
}

func TestAttemptWindowResetsCount(t *testing.T) {
	_, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	subj := app.PasswordSubject("cua-so@minibox.vn")

	failNTimes(t, u, lim, now, 4, subj)
	// Cách lần sai cuối hơn 1 giờ: đếm lại từ 1, cần thêm 4 lần nữa mới khóa.
	failNTimes(t, u, lim, now.Add(domain.AttemptWindow+time.Second), 1, subj)
	attemptDo(t, u, func(_ context.Context) error {
		return nil
	})
	later := now.Add(domain.AttemptWindow + time.Second)
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, later, subj); err != nil {
			t.Errorf("đếm phải lại từ 1 sau cửa sổ: %v", err)
			return err
		}
		return nil
	})
	failNTimes(t, u, lim, later, 4, subj)
	attemptDo(t, u, func(ctx context.Context) error {
		wantTooMany(t, lim.Check(ctx, later, subj), time.Minute)
		return nil
	})
}

func TestAttemptParallelFail(t *testing.T) {
	_, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	subj := app.PasswordSubject("song-song@minibox.vn")

	const goroutines = 10
	var wg sync.WaitGroup
	errs := make([]error, goroutines)
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = u.Do(ctx, func(ctx context.Context) error {
				return lim.Fail(ctx, now, subj)
			})
		}(i)
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// Đếm đúng 10: quá ngưỡng 5 thì Check chặn, và 10 lần sai đặt khóa gấp đôi.
	attemptDo(t, u, func(ctx context.Context) error {
		wantTooMany(t, lim.Check(ctx, now, subj), 15*time.Minute)
		return nil
	})
	// 10 lần sai với ngưỡng 5: 1m→2m→4m→8m→15m, vượt 8 phút còn 15 phút nên
	// tại mốc +9 phút vẫn còn khóa; khóa 5 lần đầu chỉ 1 phút thì đã hết.
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, now.Add(9*time.Minute), subj); err == nil {
			t.Errorf("10 lần sai phải đếm đúng: khóa còn hiệu lực ở +9m")
			return fmt.Errorf("đếm sai")
		}
		return nil
	})
}

func TestAttemptReset(t *testing.T) {
	_, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	subj := app.PasswordSubject("reset@minibox.vn")

	failNTimes(t, u, lim, now, 5, subj)
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Reset(ctx, subj); err != nil {
			t.Fatal(err)
		}
		return lim.Check(ctx, now, subj)
	})
	// Sau Reset đếm lại từ đầu: 4 lần chưa khóa.
	failNTimes(t, u, lim, now, 4, subj)
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, now, subj); err != nil {
			t.Errorf("sau Reset 4 lần sai không được khóa: %v", err)
			return err
		}
		return nil
	})
}

func TestAttemptCleanupExpiredRows(t *testing.T) {
	pool, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := now.Add(-2 * time.Hour)

	// Xóa khi hết hạn và không còn khóa; giữ khi còn khóa hoặc còn trong 1 giờ.
	oldSubj := fmt.Sprintf("old-%s", randString(t))
	youngSubj := fmt.Sprintf("young-%s", randString(t))
	lockedSubj := fmt.Sprintf("locked-%s", randString(t))
	insertRow(t, pool, oldSubj, 3, old, nil)
	insertRow(t, pool, youngSubj, 2, now.Add(-time.Minute), nil)
	lockUntil := now.Add(10 * time.Minute)
	insertRow(t, pool, lockedSubj, 5, old, &lockUntil)

	// Fail khác kích hoạt dọn tối đa 100 dòng hết hạn.
	attemptDo(t, u, func(ctx context.Context) error {
		return lim.Fail(ctx, now, app.PasswordSubject(fmt.Sprintf("kha-c%d@minibox.vn", 1)))
	})
	if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1`, oldSubj); n != 0 {
		t.Errorf("dòng quá 1 giờ và hết khóa phải bị xóa, còn %d", n)
	}
	if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1`, youngSubj); n != 1 {
		t.Errorf("dòng còn trong 1 giờ phải giữ, còn %d", n)
	}
	if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1`, lockedSubj); n != 1 {
		t.Errorf("dòng còn khóa phải giữ dù quá 1 giờ, còn %d", n)
	}
}

func TestAttemptContainsNoPlainIdentifiers(t *testing.T) {
	pool, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	email := "plaintext@minibox.vn"
	ip := "192.0.2.77"
	attemptDo(t, u, func(ctx context.Context) error {
		return lim.Fail(ctx, now, app.PasswordSubject(email), app.AddressSubject(ip))
	})
	for _, plain := range []string{email, ip} {
		if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1 OR subject LIKE '%' || $2 || '%'`, plain, plain); n != 0 {
			t.Errorf("bảng chứa %q dạng gốc", plain)
		}
	}
	// Hai loại đầu băm SHA-256 giá trị: khóa đúng SHA-256 hex.
	for _, want := range []string{
		fmt.Sprintf("%x", sha256.Sum256([]byte(email))),
		fmt.Sprintf("%x", sha256.Sum256([]byte(ip))),
	} {
		if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1`, want); n != 1 {
			t.Errorf("thiếu dòng khóa %s", want)
		}
	}
	// MFA subject: Key là id tài khoản, không băm.
	id := uuid.NewV7()
	attemptDo(t, u, func(ctx context.Context) error {
		return lim.Fail(ctx, now, app.MFASubject(id))
	})
	if n := đếmBigint(t, pool, `SELECT count(*) FROM attempt_limit WHERE subject = $1`, id.String()); n != 1 {
		t.Errorf("MFA subject phải dùng id tài khoản làm Key")
	}
}

func TestAttemptMultiSubjectOrderAndDedup(t *testing.T) {
	_, u := attemptSetup(t)
	lim := store.NewAttemptRepo()
	now := time.Now().UTC().Truncate(time.Microsecond)
	a := app.PasswordSubject("a1@minibox.vn")
	b := app.AddressSubject("198.51.100.9")

	// Nhiều subject cùng Fail một câu và bộ thứ hai đối tác thứ tự lại vẫn đạt.
	failNTimes(t, u, lim, now, 3, a, b)
	attemptDo(t, u, func(ctx context.Context) error {
		return lim.Fail(ctx, now, b, a)
	})
	attemptDo(t, u, func(ctx context.Context) error {
		if err := lim.Check(ctx, now, a); err != nil {
			t.Errorf("a mới 4 lần sai: %v", err)
			return err
		}
		return nil
	})
	failNTimes(t, u, lim, now, 1, a)
	attemptDo(t, u, func(ctx context.Context) error {
		wantTooMany(t, lim.Check(ctx, now, a), time.Minute)
		return nil
	})
}

func randString(t *testing.T) string {
	t.Helper()
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	r := rand.New(rand.NewSource(time.Now().UnixNano() + int64(rand.Intn(1_000_000))))
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

func insertRow(t *testing.T, pool *pgxpool.Pool, subject string, failures int, lastFailed time.Time, locked *time.Time) {
	t.Helper()
	var lockedUntil any
	if locked != nil {
		lockedUntil = locked.UTC()
	}
	_, err := pool.Exec(context.Background(), `
		INSERT INTO attempt_limit (id, subject, failure_count, last_failed_at, locked_until, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $4, $4)`,
		uuid.NewV7(), subject, failures, lastFailed.UTC(), lockedUntil)
	if err != nil {
		t.Fatal(err)
	}
}
