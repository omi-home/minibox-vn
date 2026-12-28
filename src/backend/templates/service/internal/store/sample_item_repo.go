package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/templates/service/internal/domain"
	"minibox/templates/service/internal/store/db"
)

var (
	errConflict = apperr.New(apperr.Conflict, "conflict", "Dữ liệu đã bị thay đổi hoặc đã tồn tại.")
	errNotFound = apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
)

func queries(ctx context.Context) *db.Queries { return db.New(uow.Tx(ctx)) }

// mapErr đổi lỗi PostgreSQL sang lỗi nghiệp vụ: không có dòng → NotFound, vi phạm duy nhất → Conflict.
func mapErr(err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		return errConflict
	}
	return err
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// utc trả thời điểm ở UTC để giá trị đọc lại bằng đúng giá trị đã lưu.
func utc(t pgtype.Timestamptz) time.Time { return t.Time.UTC() }

// SampleItemRepo lưu mặt hàng mẫu trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type SampleItemRepo struct{}

// NewSampleItemRepo tạo SampleItemRepo. Truy vấn dùng transaction trong ctx nên pool chưa được dùng đến.
func NewSampleItemRepo(_ *pgxpool.Pool) *SampleItemRepo { return &SampleItemRepo{} }

func sampleItemFromRow(r db.SampleItem) *domain.SampleItem {
	return domain.RestoreSampleItem(r.ID, r.Name, int(r.Version), utc(r.CreatedAt), utc(r.UpdatedAt))
}

// Add thêm mặt hàng mẫu mới.
func (r *SampleItemRepo) Add(ctx context.Context, item *domain.SampleItem) error {
	return mapErr(queries(ctx).InsertSampleItem(ctx, db.InsertSampleItemParams{
		ID: item.ID(), Name: item.Name(), Version: int32(item.Version()),
		CreatedAt: ts(item.CreatedAt()), UpdatedAt: ts(item.UpdatedAt()),
	}))
}

// ByID đọc mặt hàng mẫu theo id; không có trả NotFound.
func (r *SampleItemRepo) ByID(ctx context.Context, id uuid.UUID) (*domain.SampleItem, error) {
	row, err := queries(ctx).GetSampleItem(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return sampleItemFromRow(row), nil
}
