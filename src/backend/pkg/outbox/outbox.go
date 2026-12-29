// Package outbox ghi sự kiện vào bảng outbox trong cùng transaction với
// dữ liệu tạo ra nó, và dọn các dòng đã gửi quá hạn.
package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"minibox/pkg/httpx"
	"minibox/pkg/uow"

	"uuid"
)

const (
	// insertEvent thêm một dòng outbox; đến hạn gửi ngay (next_attempt_at =
	// now()) nên relay lấy được ngay sau commit.
	insertEvent = `INSERT INTO outbox
		(id, event_name, body, traceparent, attempt_count, next_attempt_at, sent_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 0, now(), null, now(), now())`

	// purgeSent xóa dòng đã gửi trước mốc 7 ngày; dòng chưa gửi (sent_at null)
	// không bao giờ bị xóa ở đây.
	purgeSent = `DELETE FROM outbox
		WHERE sent_at IS NOT NULL AND sent_at < now() - interval '7 days'`
)

// Add ghi một sự kiện bằng transaction trong ctx (uow.Tx): rollback của
// transaction nghiệp vụ thì sự kiện không tồn tại. id là UUIDv7 mới; body được
// marshal JSON trước khi ghi nên lỗi marshal trả lỗi ngay và không ghi dòng
// nào. traceparent lấy từ httpx.Traceparent(ctx): mang trace_id của ctx,
// hoặc sinh trace_id mới khi ctx chưa có trace.
func Add(ctx context.Context, event string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("outbox: marshal sự kiện %s: %w", event, err)
	}
	if _, err := uow.Tx(ctx).Exec(ctx, insertEvent,
		uuid.NewV7(), event, raw, httpx.Traceparent(ctx)); err != nil {
		return fmt.Errorf("outbox: ghi sự kiện %s: %w", event, err)
	}
	return nil
}

// Purge xóa dòng outbox đã gửi quá 7 ngày. Chạy trong một transaction riêng
// qua tx, nên lỗi thì không xóa nửa chừng.
func Purge(ctx context.Context, tx *uow.UnitOfWork) error {
	return tx.Do(ctx, func(ctx context.Context) error {
		if _, err := uow.Tx(ctx).Exec(ctx, purgeSent); err != nil {
			return fmt.Errorf("outbox: dọn sự kiện đã gửi: %w", err)
		}
		return nil
	})
}
