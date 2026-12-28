package store

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/store/db"

	"uuid"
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

func tsPtr(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return ts(*t)
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

// utc trả thời điểm ở UTC để giá trị đọc lại bằng đúng giá trị đã lưu.
func utc(t pgtype.Timestamptz) time.Time { return t.Time.UTC() }

// hashStr mã hóa băm nhị phân thành hex để lưu vào cột text.
func hashStr(h []byte) string { return hex.EncodeToString(h) }

func hashBytes(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

func textPtr(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

// newID sinh khóa chính UUIDv7.
func newID() uuid.UUID { return uuid.NewV7() }
