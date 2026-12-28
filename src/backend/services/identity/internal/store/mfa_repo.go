package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"

	"uuid"
)

// MFARepo lưu thông tin TOTP và mã khôi phục trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
// Secret được Seal bằng SecretCipher, mã khôi phục được lưu bằng Digest có khóa của hash nhận vào.
type MFARepo struct {
	cipher *SecretCipher
}

// NewMFARepo tạo MFARepo dùng cipher để mã hóa secret và băm có khóa mã khôi phục.
func NewMFARepo(c *SecretCipher) *MFARepo { return &MFARepo{cipher: c} }

// int64Ptr mã hóa bước đã dùng thành pgtype.Int8; nil khi chưa dùng.
func int64Ptr(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

// AddIfAbsent thêm credential nếu tài khoản chưa có; đã có thì giữ bản đầu, không trả lỗi.
func (r *MFARepo) AddIfAbsent(ctx context.Context, cred *domain.TOTPCredential) error {
	return mapErr(queries(ctx).InsertTOTPCredentialIfAbsent(ctx, db.InsertTOTPCredentialIfAbsentParams{
		ID: cred.ID(), AccountID: cred.AccountID(),
		SecretCiphertext: r.cipher.Seal(cred.Secret(), cred.AccountID()),
		ConfirmedAt:      tsPtr(cred.ConfirmedAt()), LastUsedStep: int64Ptr(cred.LastUsedStep()),
		CreatedAt: ts(cred.CreatedAt()), UpdatedAt: ts(cred.UpdatedAt()),
	}))
}

// ForUpdate đọc và khóa credential của tài khoản, giải mã secret về dạng gốc; không có trả NotFound.
func (r *MFARepo) ForUpdate(ctx context.Context, accountID uuid.UUID) (*domain.TOTPCredential, error) {
	row, err := queries(ctx).GetTOTPCredentialForUpdate(ctx, accountID)
	if err != nil {
		return nil, mapErr(err)
	}
	secret, err := r.cipher.Open(row.SecretCiphertext, row.AccountID)
	if err != nil {
		return nil, fmt.Errorf("store: giải mã secret TOTP: %w", err)
	}
	var lastStep *int64
	if row.LastUsedStep.Valid {
		v := row.LastUsedStep.Int64
		lastStep = &v
	}
	return domain.RestoreTOTPCredential(row.ID, row.AccountID, secret, timePtr(row.ConfirmedAt),
		lastStep, utc(row.CreatedAt), utc(row.UpdatedAt)), nil
}

// Save lưu credential đã đổi.
func (r *MFARepo) Save(ctx context.Context, cred *domain.TOTPCredential) error {
	return queries(ctx).UpdateTOTPCredential(ctx, db.UpdateTOTPCredentialParams{
		ID: cred.ID(), SecretCiphertext: r.cipher.Seal(cred.Secret(), cred.AccountID()),
		ConfirmedAt: tsPtr(cred.ConfirmedAt()), LastUsedStep: int64Ptr(cred.LastUsedStep()),
		UpdatedAt: ts(cred.UpdatedAt()),
	})
}

// ReplaceRecoveryCodes thay toàn bộ mã khôi phục của tài khoản bằng Digest có khóa của từng hash lúc now.
func (r *MFARepo) ReplaceRecoveryCodes(ctx context.Context, accountID uuid.UUID, hashes [][]byte, now time.Time) error {
	q := queries(ctx)
	if err := q.DeleteRecoveryCodes(ctx, accountID); err != nil {
		return mapErr(err)
	}
	for _, h := range hashes {
		if err := q.InsertRecoveryCode(ctx, db.InsertRecoveryCodeParams{
			ID: newID(), AccountID: accountID,
			CodeHash: hashStr(r.cipher.Digest(h, accountID)), CreatedAt: ts(now),
		}); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// UseRecoveryCode đánh dấu mã khớp với Digest có khóa của hash đã dùng lúc now bằng một câu UPDATE WHERE used_at IS NULL;
// trả true khi đúng một hàng bị đổi, sai mã hoặc mã đã dùng trả false.
func (r *MFARepo) UseRecoveryCode(ctx context.Context, accountID uuid.UUID, hash []byte, now time.Time) (bool, error) {
	n, err := queries(ctx).MarkRecoveryCodeUsed(ctx, db.MarkRecoveryCodeUsedParams{
		AccountID: accountID, UsedAt: ts(now),
		CodeHash: hashStr(r.cipher.Digest(hash, accountID)),
	})
	if err != nil {
		return false, mapErr(err)
	}
	return n == 1, nil
}

// Enabled báo cáo tài khoản đã có credential đã xác nhận. Câu EXISTS không khóa
// dòng và không đọc secret, nên không chờ ForUpdate và không lỗi khi secret hỏng.
func (r *MFARepo) Enabled(ctx context.Context, accountID uuid.UUID) (bool, error) {
	enabled, err := queries(ctx).MFAEnabled(ctx, accountID)
	if err != nil {
		return false, mapErr(err)
	}
	return enabled, nil
}

// Delete xóa credential rồi mọi mã khôi phục của tài khoản.
// Quy tắc chung: luôn khóa dòng totp_credential trước khi chạm recovery_code; Delete
// xóa credential trước để chờ transaction đang giữ khóa, khi đó mã vừa commit hiện ra
// và bị xóa ở câu sau, tránh sót mã và deadlock với mạch ForUpdate rồi UseRecoveryCode.
func (r *MFARepo) Delete(ctx context.Context, accountID uuid.UUID) error {
	q := queries(ctx)
	if err := q.DeleteTOTPCredential(ctx, accountID); err != nil {
		return mapErr(err)
	}
	return mapErr(q.DeleteRecoveryCodes(ctx, accountID))
}
