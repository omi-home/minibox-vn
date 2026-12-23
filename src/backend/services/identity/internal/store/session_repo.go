package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"

	"uuid"
)

// SessionRepo lưu phiên và chuỗi refresh token trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type SessionRepo struct{}

// NewSessionRepo tạo SessionRepo. Truy vấn dùng transaction trong ctx nên pool chưa được dùng đến.
func NewSessionRepo(_ *pgxpool.Pool) *SessionRepo { return &SessionRepo{} }

// Add thêm phiên cùng refresh token đầu tiên.
func (r *SessionRepo) Add(ctx context.Context, s domain.Session, tokenHash []byte) error {
	q := queries(ctx)
	if err := q.InsertSession(ctx, db.InsertSessionParams{
		ID: s.ID(), AccountID: s.AccountID(), AuthenticatedAt: ts(s.AuthenticatedAt()),
		LastRefreshedAt: ts(s.LastRefreshedAt()), ExpiresAt: ts(s.ExpiresAt()), RevokedAt: tsPtr(s.RevokedAt()),
		CreatedAt: ts(s.CreatedAt()), UpdatedAt: ts(s.UpdatedAt()), AuthenticationMethods: s.Methods(),
	}); err != nil {
		return mapErr(err)
	}
	return r.addToken(ctx, s, tokenHash)
}

func (r *SessionRepo) addToken(ctx context.Context, s domain.Session, hash []byte) error {
	return mapErr(queries(ctx).InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
		ID: newID(), SessionID: s.ID(), TokenHash: hashStr(hash), CreatedAt: ts(s.UpdatedAt()),
	}))
}

// ForUpdate đọc và khóa phiên cùng dòng token theo băm refresh token; used báo token đã đổi lấy token mới.
// Khóa cả dòng token để transaction chờ khóa đọc lại used mới nhất thay vì giá trị lúc bắt đầu chờ.
// Không thấy token trả NotFound.
func (r *SessionRepo) ForUpdate(ctx context.Context, tokenHash []byte) (domain.Session, bool, error) {
	row, err := queries(ctx).GetSessionByTokenForUpdate(ctx, hashStr(tokenHash))
	if err != nil {
		return domain.Session{}, false, mapErr(err)
	}
	return domain.RestoreSession(row.ID, row.AccountID, utc(row.AuthenticatedAt), utc(row.LastRefreshedAt),
		utc(row.ExpiresAt), timePtr(row.RevokedAt), utc(row.CreatedAt), utc(row.UpdatedAt),
		row.AuthenticationMethods), row.Used, nil
}

// Rotate lưu phiên, đánh dấu oldHash đã dùng và thêm newHash.
func (r *SessionRepo) Rotate(ctx context.Context, s domain.Session, oldHash, newHash []byte) error {
	if err := r.Save(ctx, s); err != nil {
		return err
	}
	if err := queries(ctx).MarkRefreshTokenUsed(ctx, db.MarkRefreshTokenUsedParams{
		TokenHash: hashStr(oldHash), UsedAt: ts(s.UpdatedAt()),
	}); err != nil {
		return mapErr(err)
	}
	return r.addToken(ctx, s, newHash)
}

// Save lưu phiên, ví dụ sau khi thu hồi hoặc xác nhận MFA.
func (r *SessionRepo) Save(ctx context.Context, s domain.Session) error {
	return queries(ctx).UpdateSession(ctx, db.UpdateSessionParams{
		ID: s.ID(), AuthenticatedAt: ts(s.AuthenticatedAt()),
		LastRefreshedAt: ts(s.LastRefreshedAt()), ExpiresAt: ts(s.ExpiresAt()),
		RevokedAt: tsPtr(s.RevokedAt()), AuthenticationMethods: s.Methods(), UpdatedAt: ts(s.UpdatedAt()),
	})
}

// RevokeAll thu hồi mọi phiên chưa thu hồi của tài khoản tại now; except (nil thì không giữ phiên nào) được giữ lại.
// Phiên đã thu hồi giữ thời điểm cũ.
func (r *SessionRepo) RevokeAll(ctx context.Context, accountID uuid.UUID, except *uuid.UUID, now time.Time) error {
	excl := ""
	if except != nil {
		excl = except.String()
	}
	return queries(ctx).RevokeAllSessions(ctx, db.RevokeAllSessionsParams{
		AccountID: accountID, Column2: excl, RevokedAt: ts(now),
	})
}
