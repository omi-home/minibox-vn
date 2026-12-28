package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/templates/service/internal/store/db"
)

// KnownAccountRepo lưu tài khoản đã biết trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type KnownAccountRepo struct{}

// NewKnownAccountRepo tạo KnownAccountRepo. Truy vấn dùng transaction trong ctx nên pool chưa được dùng đến.
func NewKnownAccountRepo(_ *pgxpool.Pool) *KnownAccountRepo { return &KnownAccountRepo{} }

// Save ghi hoặc cập nhật tài khoản đã biết theo id.
func (r *KnownAccountRepo) Save(ctx context.Context, id uuid.UUID, kind string, registeredAt time.Time) error {
	return mapErr(queries(ctx).UpsertKnownAccount(ctx, db.UpsertKnownAccountParams{
		ID: id, Kind: kind, RegisteredAt: ts(registeredAt),
	}))
}
