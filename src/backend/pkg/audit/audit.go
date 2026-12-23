// Package audit ghi nhật ký thay đổi trong cùng transaction với nghiệp vụ.
package audit

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"minibox/pkg/currentuser"
	"minibox/pkg/httpx"
	"minibox/pkg/uow"

	"uuid"
)

// Party là một bên tham gia ghi nhật ký: người thực hiện hoặc đối tượng bị tác động.
type Party struct {
	// Kind là loại của Party, ví dụ "account" hoặc "role".
	Kind string
	// ID là định danh của Party.
	ID uuid.UUID
	// Name là tên hiển thị của Party tại thời điểm ghi.
	Name string
}

// Entry là một dòng nhật ký cần ghi.
type Entry struct {
	// Action là mã thao tác, ví dụ "staff_locked".
	Action string
	// Actor là người thực hiện; nil thì lấy từ currentuser trong context, không có cả hai thì cột actor null.
	Actor *Party
	// Target là đối tượng bị tác động.
	Target Party
	// Before là các giá trị trước khi đổi; nil được ghi thành mảng rỗng.
	Before []string
	// After là các giá trị sau khi đổi; nil được ghi thành mảng rỗng.
	After []string
}

type ctxKey struct{}

// WithActorName trả context con mang tên người thực hiện để Writer ghi vào actor_name khi Entry không có Actor.
func WithActorName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, ctxKey{}, name)
}

func actorNameFrom(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(string)
	return s
}

// Writer ghi nhật ký bằng transaction trong context.
type Writer struct{}

// Write chèn một dòng audit_log bằng uow.Tx(ctx); created_at = updated_at = now().
// Before và After nil được ghi thành mảng rỗng để khớp cột text[] NOT NULL.
func (Writer) Write(ctx context.Context, e Entry) error {
	actorID := pgtype.UUID{}
	actorName := pgtype.Text{}
	if e.Actor != nil {
		actorID = pgtype.UUID{Bytes: [16]byte(e.Actor.ID), Valid: true}
		actorName = pgtype.Text{String: e.Actor.Name, Valid: e.Actor.Name != ""}
	} else {
		if u, ok := currentuser.From(ctx); ok {
			actorID = pgtype.UUID{Bytes: [16]byte(u.ID), Valid: true}
		}
		name := actorNameFrom(ctx)
		actorName = pgtype.Text{String: name, Valid: name != ""}
	}

	trace := httpx.TraceID(ctx)
	traceID := pgtype.Text{String: trace, Valid: trace != ""}

	if e.Before == nil {
		e.Before = []string{}
	}
	if e.After == nil {
		e.After = []string{}
	}

	const insertAuditLog = `INSERT INTO audit_log
		(id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
		 before_values, after_values, trace_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), now())`

	_, err := uow.Tx(ctx).Exec(ctx, insertAuditLog,
		uuid.NewV7(),
		actorID,
		actorName,
		e.Action,
		e.Target.Kind,
		e.Target.ID,
		e.Target.Name,
		e.Before,
		e.After,
		traceID,
	)
	if err != nil {
		return fmt.Errorf("audit: ghi nhật ký: %w", err)
	}
	return nil
}
