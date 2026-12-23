package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"
)

// AttemptRepo đếm lần thử sai trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type AttemptRepo struct{}

// NewAttemptRepo tạo AttemptRepo.
func NewAttemptRepo() *AttemptRepo { return &AttemptRepo{} }

// Check kiểm tra các đối tượng: còn bị khóa thì trả TooManyAttempts kèm thời
// gian chờ.
func (r *AttemptRepo) Check(ctx context.Context, now time.Time, subjects ...app.AttemptSubject) error {
	wait, err := r.lockWait(ctx, now, subjects...)
	if err != nil {
		return err
	}
	if wait > 0 {
		return domain.TooManyAttempts(wait)
	}
	return nil
}

// Reserve đếm trước một lần thử cho đối tượng trong một bước nguyên tử:
// còn khóa thì trả TooManyAttempts kèm thời gian chờ và không đếm; không thì
// đếm một lần thử và đặt khóa theo ngưỡng như Fail, rồi dọn tối đa 100 dòng
// hết hạn. Câu upsert chỉ cập nhật khi không khóa hàm ý việc giữ dòng
// serialize mọi Reserve song song, kể cả khi dòng chưa tồn tại.
func (r *AttemptRepo) Reserve(ctx context.Context, now time.Time, subject app.AttemptSubject) error {
	q := queries(ctx)
	count, err := q.ReserveAttemptFailure(ctx, db.ReserveAttemptFailureParams{
		ID: newID(), Subject: subject.Key, LastFailedAt: ts(now), LastFailedAt_2: ts(now.Add(-domain.AttemptWindow)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return r.lockedError(ctx, now, subject)
	}
	if err != nil {
		return mapErr(err)
	}
	if err := r.setLockIfNeeded(ctx, now, subject, int(count)); err != nil {
		return err
	}
	return r.cleanupExpired(ctx, now)
}

// Fail ghi thêm một lần thử sai cho các đối tượng trong cùng transaction:
// tăng bộ đếm (đặt lại khi lần sai cuối quá cửa sổ), đặt khóa theo ngưỡng,
// rồi dọn tối đa 100 dòng hết hạn.
func (r *AttemptRepo) Fail(ctx context.Context, now time.Time, subjects ...app.AttemptSubject) error {
	q := queries(ctx)
	for _, s := range sortedSubjects(subjects) {
		count, err := q.UpsertAttemptFailure(ctx, db.UpsertAttemptFailureParams{
			ID: newID(), Subject: s.Key, LastFailedAt: ts(now), LastFailedAt_2: ts(now.Add(-domain.AttemptWindow)),
		})
		if err != nil {
			return mapErr(err)
		}
		if err := r.setLockIfNeeded(ctx, now, s, int(count)); err != nil {
			return err
		}
	}
	return r.cleanupExpired(ctx, now)
}

// cleanupExpired xóa tối đa 100 dòng quá cửa sổ và đã hết khóa, dùng chung
// cho Fail và Reserve để bảng không phình khi thử email ngẫu nhiên.
func (r *AttemptRepo) cleanupExpired(ctx context.Context, now time.Time) error {
	return queries(ctx).DeleteExpiredAttempts(ctx, db.DeleteExpiredAttemptsParams{
		LastFailedAt: ts(now.Add(-domain.AttemptWindow)), LockedUntil: ts(now), Limit: 100,
	})
}

// setLockIfNeeded đặt thời gian hết khóa tạm khi số lần thử đã đạt ngưỡng.
func (r *AttemptRepo) setLockIfNeeded(ctx context.Context, now time.Time, subject app.AttemptSubject, failures int) error {
	if d := domain.LockDuration(failures, subject.Threshold); d > 0 {
		locked := now.Add(d)
		if err := queries(ctx).SetAttemptLockedUntil(ctx, db.SetAttemptLockedUntilParams{
			Subject: subject.Key, LockedUntil: ts(locked), UpdatedAt: ts(now),
		}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// lockedError trả TooManyAttempts kèm thời gian chờ còn lại của đối tượng
// đang khóa, tái dùng lockWait của Check.
func (r *AttemptRepo) lockedError(ctx context.Context, now time.Time, subject app.AttemptSubject) error {
	wait, err := r.lockWait(ctx, now, subject)
	if err != nil {
		return err
	}
	return domain.TooManyAttempts(wait)
}

// Reset xóa bộ đếm của đối tượng.
func (r *AttemptRepo) Reset(ctx context.Context, subject app.AttemptSubject) error {
	return queries(ctx).DeleteAttempt(ctx, subject.Key)
}

// lockWait trả thời gian chờ tối đa còn lại nếu có đối tượng đang bị khóa.
// Đọc bằng khóa hàng FOR UPDATE để thấy giá trị mới nhất khi transaction khác
// đang giữ khóa.
func (r *AttemptRepo) lockWait(ctx context.Context, now time.Time, subjects ...app.AttemptSubject) (time.Duration, error) {
	var wait time.Duration
	q := queries(ctx)
	for _, s := range sortedSubjects(subjects) {
		row, err := q.GetAttemptForUpdate(ctx, s.Key)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, mapErr(err)
		}
		if !row.LockedUntil.Valid {
			continue
		}
		until := row.LockedUntil.Time.UTC()
		if d := until.Sub(now); d > wait {
			wait = d
		}
	}
	return wait, nil
}

// sortedSubjects sắp xếp theo Key và bỏ trùng Key để xử lý nhiều đối tượng
// theo thứ tự khóa cố định, tránh deadlock.
func sortedSubjects(subjects []app.AttemptSubject) []app.AttemptSubject {
	out := slices.Clone(subjects)
	slices.SortFunc(out, func(a, b app.AttemptSubject) int { return strings.Compare(a.Key, b.Key) })
	return slices.CompactFunc(out, func(a, b app.AttemptSubject) bool { return a.Key == b.Key })
}
