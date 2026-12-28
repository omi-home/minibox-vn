// Package inbox xử lý mỗi message nhận từ broker đúng một lần: message id được
// ghi vào bảng inbox trong cùng transaction với kết quả xử lý.
package inbox

import (
	"context"
	"errors"
	"fmt"

	"minibox/pkg/httpx"
	"minibox/pkg/uow"

	"uuid"
)

const (
	// insertMessage giữ message id; id đã có thì không thêm dòng nào.
	insertMessage = `INSERT INTO inbox (id, event_name, created_at, updated_at)
		VALUES ($1, $2, now(), now()) ON CONFLICT DO NOTHING`

	purgeExpired = `DELETE FROM inbox WHERE created_at < now() - interval '30 days'`
)

// ErrMalformed báo message không đọc được, thử lại cũng vô ích. Handler bọc
// lỗi này khi body không đọc được.
var ErrMalformed = errors.New("inbox: message không đọc được")

// Message là một sự kiện nhận từ broker.
type Message struct {
	// ID là message id do phía gửi đặt, dùng để khử trùng.
	ID uuid.UUID
	// Event là tên sự kiện; Body là nội dung JSON.
	Event string
	Body  []byte
	// Traceparent là trace W3C của request tạo ra sự kiện.
	Traceparent string
}

// Handler xử lý một message trong transaction của ctx (uow.Tx); trả lỗi thì
// mọi thứ đã ghi bị rollback.
type Handler func(ctx context.Context, m Message) error

// Processor chuyển message tới Handler theo tên sự kiện, mỗi message id một lần.
type Processor struct {
	tx       *uow.UnitOfWork
	ping     func(context.Context) error
	handlers map[string]Handler
}

// NewProcessor tạo Processor chạy trên tx; handlers có khóa là tên sự kiện.
// ping kiểm DB của tx còn trả lời không, để phân biệt mất DB với message lỗi.
func NewProcessor(tx *uow.UnitOfWork, ping func(context.Context) error, handlers map[string]Handler) *Processor {
	return &Processor{tx: tx, ping: ping, handlers: handlers}
}

// Process xử lý m tới khi có kết quả cuối, chặn trong lúc chờ thử lại: nil là
// xong, lỗi bọc ErrDeadLetter là phải chuyển m sang dead-letter, ctx.Err() là
// đang dừng và m chưa được xử lý.
func (p *Processor) Process(ctx context.Context, m Message) error {
	return retry(httpx.WithTraceparent(ctx, m.Traceparent), m, p.handleOnce, p.ping)
}

// handleOnce ghi message id vào inbox rồi chạy Handler trong cùng transaction.
// Id đã có thì bỏ qua và trả nil; hai lần xử lý song song cùng id thì lần sau
// chờ lần trước ở câu INSERT. Sự kiện không có Handler trả ErrMalformed.
func (p *Processor) handleOnce(ctx context.Context, m Message) error {
	handle, ok := p.handlers[m.Event]
	if !ok {
		return fmt.Errorf("inbox: sự kiện %q không có handler: %w", m.Event, ErrMalformed)
	}
	return p.tx.Do(ctx, func(ctx context.Context) error {
		tag, err := uow.Tx(ctx).Exec(ctx, insertMessage, m.ID, m.Event)
		if err != nil {
			return fmt.Errorf("inbox: ghi message %s: %w", m.ID, err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return handle(ctx, m)
	})
}

// Purge xóa dòng inbox cũ hơn 30 ngày. Chạy trong một transaction riêng qua
// tx, nên lỗi thì không xóa nửa chừng.
func Purge(ctx context.Context, tx *uow.UnitOfWork) error {
	return tx.Do(ctx, func(ctx context.Context) error {
		if _, err := uow.Tx(ctx).Exec(ctx, purgeExpired); err != nil {
			return fmt.Errorf("inbox: dọn message quá hạn: %w", err)
		}
		return nil
	})
}
