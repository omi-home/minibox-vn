package store

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"

	"uuid"
)

var (
	errConflict = apperr.New(apperr.Conflict, "conflict", "Dữ liệu đã bị thay đổi hoặc đã tồn tại.")
	errNotFound = apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
)

// AccountRepo lưu tài khoản và token kích hoạt trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type AccountRepo struct{}

// NewAccountRepo tạo AccountRepo. Truy vấn dùng transaction trong ctx nên pool chưa được dùng đến.
func NewAccountRepo(_ *pgxpool.Pool) *AccountRepo { return &AccountRepo{} }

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

func accountFromRow(r db.Account) *domain.Account {
	var username *string
	if r.Username.Valid {
		username = &r.Username.String
	}
	return domain.RestoreAccount(r.ID, domain.AccountKind(r.Kind), r.Email, r.EmailNormalized, username,
		r.DisplayName, r.PasswordHash.String, domain.AccountStatus(r.Status), int(r.Version),
		utc(r.CreatedAt), utc(r.UpdatedAt))
}

func passwordText(a *domain.Account) pgtype.Text {
	return pgtype.Text{String: a.PasswordHash(), Valid: a.PasswordHash() != ""}
}

// Add thêm tài khoản mới; email hoặc tên đăng nhập trùng trả Conflict.
func (r *AccountRepo) Add(ctx context.Context, a *domain.Account) error {
	return mapErr(queries(ctx).InsertAccount(ctx, db.InsertAccountParams{
		ID: a.ID(), Kind: string(a.Kind()), Email: a.Email(), EmailNormalized: a.EmailNormalized(),
		Username: textPtr(a.Username()), DisplayName: a.DisplayName(), PasswordHash: passwordText(a),
		Status: string(a.Status()), Version: int32(a.Version()),
		CreatedAt: ts(a.CreatedAt()), UpdatedAt: ts(a.UpdatedAt()),
	}))
}

// Update lưu tài khoản theo khóa lạc quan; version cũ trả Conflict. Thành công thì gọi a.Saved.
func (r *AccountRepo) Update(ctx context.Context, a *domain.Account) error {
	n, err := queries(ctx).UpdateAccount(ctx, db.UpdateAccountParams{
		ID: a.ID(), Email: a.Email(), EmailNormalized: a.EmailNormalized(), Username: textPtr(a.Username()),
		DisplayName: a.DisplayName(), PasswordHash: passwordText(a), Status: string(a.Status()),
		UpdatedAt: ts(a.UpdatedAt()), Version: int32(a.Version()),
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return errConflict
	}
	a.Saved(a.Version() + 1)
	return nil
}

// ByID đọc tài khoản theo id; không có trả NotFound.
func (r *AccountRepo) ByID(ctx context.Context, id uuid.UUID) (*domain.Account, error) {
	row, err := queries(ctx).GetAccountByID(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return accountFromRow(row), nil
}

// ByIdentifier đọc tài khoản theo email đã chuẩn hóa hoặc tên đăng nhập; không có trả NotFound.
func (r *AccountRepo) ByIdentifier(ctx context.Context, normalized string) (*domain.Account, error) {
	row, err := queries(ctx).GetAccountByIdentifier(ctx, normalized)
	if err != nil {
		return nil, mapErr(err)
	}
	return accountFromRow(row), nil
}

// Staff trả tài khoản nhân viên đầu tiên, hoặc (nil, nil) khi chưa có.
func (r *AccountRepo) Staff(ctx context.Context) (*domain.Account, error) {
	row, err := queries(ctx).GetFirstStaff(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return accountFromRow(row), nil
}

// LockOwnerCreation khóa việc tạo chủ shop đến hết transaction.
func (r *AccountRepo) LockOwnerCreation(ctx context.Context) error {
	return queries(ctx).LockOwnerCreation(ctx)
}

// AddActivation thêm token kích hoạt.
func (r *AccountRepo) AddActivation(ctx context.Context, t *domain.ActivationToken) error {
	return mapErr(queries(ctx).InsertActivation(ctx, db.InsertActivationParams{
		ID: t.ID(), AccountID: t.AccountID(), TokenHash: hashStr(t.TokenHash()), ExpiresAt: ts(t.ExpiresAt()),
		UsedAt: tsPtr(t.UsedAt()), CreatedAt: ts(t.CreatedAt()), UpdatedAt: ts(t.UpdatedAt()),
	}))
}

// ActivationForUpdate đọc và khóa token kích hoạt theo băm; không có trả NotFound.
func (r *AccountRepo) ActivationForUpdate(ctx context.Context, hash []byte) (*domain.ActivationToken, error) {
	row, err := queries(ctx).GetActivationForUpdate(ctx, hashStr(hash))
	if err != nil {
		return nil, mapErr(err)
	}
	return domain.RestoreActivationToken(row.ID, row.AccountID, hashBytes(row.TokenHash), utc(row.ExpiresAt),
		timePtr(row.UsedAt), utc(row.CreatedAt), utc(row.UpdatedAt)), nil
}

// SaveActivation lưu token kích hoạt đã đổi.
func (r *AccountRepo) SaveActivation(ctx context.Context, t *domain.ActivationToken) error {
	return queries(ctx).UpdateActivation(ctx, db.UpdateActivationParams{
		ID: t.ID(), UsedAt: tsPtr(t.UsedAt()), UpdatedAt: ts(t.UpdatedAt()),
	})
}

// DeleteActivations xóa mọi token kích hoạt của tài khoản.
func (r *AccountRepo) DeleteActivations(ctx context.Context, accountID uuid.UUID) error {
	return queries(ctx).DeleteActivations(ctx, accountID)
}

// newID sinh khóa chính UUIDv7.
func newID() uuid.UUID { return uuid.NewV7() }
