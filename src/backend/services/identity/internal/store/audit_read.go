package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/store/db"

	"uuid"
)

// AuditReader đọc nhật ký trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type AuditReader struct{}

// NewAuditReader tạo AuditReader.
func NewAuditReader() *AuditReader { return &AuditReader{} }

// textOrNull mã hóa chuỗi thành pgtype.Text; rỗng thành NULL để không lọc.
func textOrNull(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

// auditParams đổi bộ lọc dùng chung của hai truy vấn đếm và liệt kê.
func auditParams(f query.AuditFilter) (actorID, subjectID *uuid.UUID, action pgtype.Text, fromAt, toAt pgtype.Timestamptz) {
	return f.ActorID, f.SubjectID, textOrNull(f.Action), tsPtr(f.From), tsPtr(f.To)
}

// List đếm tổng số dòng khớp bộ lọc rồi liệt kê một trang mới nhất trước: trang vượt cuối
// trả danh sách rỗng nhưng Total vẫn đúng. Tên người thực hiện lấy từ account, thiếu thì
// lấy actor_name đã ghi.
func (r *AuditReader) List(ctx context.Context, f query.AuditFilter) (query.AuditPage, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	actorID, subjectID, action, fromAt, toAt := auditParams(f)
	q := queries(ctx)
	total, err := q.CountFilteredAudit(ctx, db.CountFilteredAuditParams{
		ActorID: actorID, SubjectID: subjectID, ActionFilter: action, FromAt: fromAt, ToAt: toAt,
	})
	if err != nil {
		return query.AuditPage{}, mapErr(err)
	}
	// Trang quá trang cuối (kể cả Page rất lớn) không tính OFFSET để tránh tràn int32.
	if int64(f.Page-1) > total/int64(query.AuditPageSize) {
		return query.AuditPage{Items: []query.AuditView{}, Total: int(total)}, nil
	}
	offset := int32((f.Page - 1) * query.AuditPageSize)
	rows, err := q.ListFilteredAudit(ctx, db.ListFilteredAuditParams{
		ActorID: actorID, SubjectID: subjectID, ActionFilter: action, FromAt: fromAt, ToAt: toAt,
		LimitRows: query.AuditPageSize, OffsetRows: offset,
	})
	if err != nil {
		return query.AuditPage{}, mapErr(err)
	}
	items := make([]query.AuditView, 0, len(rows))
	for _, row := range rows {
		before := row.BeforeValues
		if before == nil {
			before = []string{}
		}
		after := row.AfterValues
		if after == nil {
			after = []string{}
		}
		items = append(items, query.AuditView{
			ID: row.ID, At: utc(row.CreatedAt), ActorName: row.ActorNameResolved,
			Action: row.Action, TargetName: row.TargetName, Before: before, After: after,
		})
	}
	return query.AuditPage{Items: items, Total: int(total)}, nil
}
