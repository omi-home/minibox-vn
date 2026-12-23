package store

import (
	"context"
	"errors"
	"slices"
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
		if d := domain.LockDuration(int(count), s.Threshold); d > 0 {
			locked := now.Add(d)
			if err := q.SetAttemptLockedUntil(ctx, db.SetAttemptLockedUntilParams{
				Subject: s.Key, LockedUntil: ts(locked),
			}); err != nil {
				return mapErr(err)
			}
		}
	}
	return q.DeleteExpiredAttempts(ctx, db.DeleteExpiredAttemptsParams{
		LastFailedAt: ts(now.Add(-domain.AttemptWindow)), LockedUntil: ts(now), Limit: 100,
	})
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

// sortedSubjects sắp xếp theo Key và bỏ trùng để xử lý nhiều đối tượng theo
// thứ tự khóa cố định, tránh deadlock.
func sortedSubjects(subjects []app.AttemptSubject) []app.AttemptSubject {
	out := slices.Clone(subjects)
	slices.SortFunc(out, func(a, b app.AttemptSubject) int {
		switch {
		case a.Key < b.Key:
			return -1
		case a.Key > b.Key:
			return 1
		default:
			return 0
		}
	})
	deduped := out[:0]
	for i, s := range out {
		if i > 0 && s.Key == out[i-1].Key {
			continue
		}
		deduped = append(deduped, s)
	}
	return deduped
}
