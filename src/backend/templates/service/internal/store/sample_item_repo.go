package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/templates/service/internal/domain"
	"minibox/templates/service/internal/store/db"
)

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
