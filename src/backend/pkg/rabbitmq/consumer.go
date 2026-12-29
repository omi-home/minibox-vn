package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"minibox/pkg/inbox"

	"uuid"
)

// maxReconnectWait là khoảng chờ dài nhất giữa hai lần nối lại của Consume.
const maxReconnectWait = 30 * time.Second

var (
	errDeliveryStopped  = errors.New("rabbitmq: broker ngừng giao message")
	errInvalidMessageID = errors.New("rabbitmq: message id không phải UUID hợp lệ")
)

// Queue là queue bền của một service cùng các sự kiện nó nghe.
type Queue struct {
	// Name là tên queue; dead-letter là exchange và queue <Name>.dead-letter.
	Name string
	// Events là tên các sự kiện, mỗi tên là một exchange do phía gửi khai.
	Events []string
}

// Consume khai q rồi chuyển từng message tới process, lần lượt, cho tới khi ctx
// hủy. process trả nil thì message được xác nhận; lỗi bọc inbox.ErrDeadLetter
// thì message sang dead-letter rồi mới được xác nhận; lỗi khác thì message trở
// lại queue và được giao lại. Message có id không phải UUID hợp lệ vào thẳng
// dead-letter. Mất kết nối, hoặc còn exchange chưa tồn tại, thì Consume nối lại
// sau 1s, 2s, 4s, ... tối đa 30 giây.
func Consume(ctx context.Context, url string, q Queue, process func(context.Context, inbox.Message) error) {
	keepConsuming(ctx, q.Name, func(ctx context.Context) (bool, error) {
		return consume(ctx, url, q, process)
	})
}

// keepConsuming gọi lại once sau mỗi lần nó dừng, cho tới khi ctx hủy. once
// báo healthy thì khoảng chờ trở về 1 giây.
func keepConsuming(ctx context.Context, queue string, once func(context.Context) (healthy bool, err error)) {
	wait := time.Second
	for {
		healthy, err := once(ctx)
		if ctx.Err() != nil {
			return
		}
		if healthy {
			wait = time.Second
		}
		slog.WarnContext(ctx, "rabbitmq: consumer dừng, sẽ nối lại", "queue", queue, "retry_in", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, maxReconnectWait)
	}
}

// consume nhận message trên một kết nối mới tới khi có lỗi; mọi message chưa
// xác nhận trở lại queue khi kết nối đóng. ctx hủy thì socket bị đóng, vì các
// lệnh của amqp091 không nhận ctx. healthy là false khi lỗi xảy ra trước lúc
// xong message đầu tiên, để message không chuyển đi được không bị giao lại dồn dập.
func consume(ctx context.Context, url string, q Queue, process func(context.Context, inbox.Message) error) (healthy bool, err error) {
	s, err := connect(ctx, url)
	if err != nil {
		return false, err
	}
	defer func() { _ = s.conn.CloseDeadline(time.Now().Add(closeTimeout)) }()
	stop := context.AfterFunc(ctx, func() { s.socket.Close() })
	defer stop()

	deliveries, err := s.subscribe(q)
	if err != nil {
		return false, err
	}
	for d := range deliveries { // đóng khi mất kết nối, kể cả do ctx hủy
		if err := s.handle(ctx, q, d, process); err != nil {
			return healthy, err
		}
		healthy = true
	}
	return true, s.cause(errDeliveryStopped)
}

// step là một lệnh chuẩn bị gửi tới broker; name nêu lệnh đó trong lỗi.
type step struct {
	name string
	run  func() error
}

// runSteps chạy lần lượt steps và dừng ở lỗi đầu tiên.
func (s *session) runSteps(steps ...step) error {
	for _, step := range steps {
		if err := step.run(); err != nil {
			return fmt.Errorf("%s: %w", step.name, s.cause(err))
		}
	}
	return nil
}

// subscribe khai dead-letter và queue của q, gắn queue vào các sự kiện rồi bắt
// đầu nhận, mỗi lúc một message.
func (s *session) subscribe(q Queue) (deliveries <-chan amqp.Delivery, err error) {
	err = s.runSteps(append(s.deadLetterSteps(q),
		step{"khai queue " + q.Name, func() error {
			_, err := s.ch.QueueDeclare(q.Name, true, false, false, false, nil)
			return err
		}},
		step{"gắn sự kiện", func() error { return s.bindEvents(q) }},
		step{"đặt prefetch", func() error { return s.ch.Qos(1, 0, false) }},
		step{"nhận từ queue " + q.Name, func() (err error) {
			deliveries, err = s.ch.Consume(q.Name, "", false, false, false, false, nil)
			return err
		}},
	)...)
	return deliveries, err
}

// bindEvents gắn queue của q vào mọi exchange đã có rồi mới báo các exchange
// còn thiếu, để sự kiện của exchange đã có nằm chờ trong queue thay vì mất.
//
// shortcut: thiếu một exchange thì cả queue chờ; tách phần gắn lại chạy nền khi một service nghe nhiều nguồn
func (s *session) bindEvents(q Queue) error {
	var missing []error
	for _, event := range q.Events {
		if err := s.bind(q.Name, event); err != nil {
			missing = append(missing, fmt.Errorf("gắn queue %s vào exchange %s: %w", q.Name, event, err))
		}
	}
	return errors.Join(missing...)
}

// bind gắn queue vào exchange của event trên một channel riêng, vì broker đóng
// channel khi exchange chưa tồn tại.
func (s *session) bind(queue, event string) error {
	ch, err := s.conn.Channel()
	if err != nil {
		return err
	}
	defer func() { _ = ch.Close() }()
	return ch.QueueBind(queue, "", event, false, nil)
}

// deadLetterName trả tên chung của exchange và queue dead-letter của q.
func deadLetterName(q Queue) string { return q.Name + ".dead-letter" }

// deadLetterSteps khai exchange fanout và queue dead-letter của q. Phải qua
// exchange riêng vì user của service không được ghi vào exchange mặc định.
func (s *session) deadLetterSteps(q Queue) []step {
	name := deadLetterName(q)
	return []step{
		{"khai exchange " + name, func() error {
			return s.ch.ExchangeDeclare(name, amqp.ExchangeFanout, true, false, false, false, nil)
		}},
		{"khai queue " + name, func() error {
			_, err := s.ch.QueueDeclare(name, true, false, false, false, nil)
			return err
		}},
		{"gắn queue " + name, func() error { return s.ch.QueueBind(name, "", name, false, nil) }},
	}
}

// handle đưa d qua process rồi xác nhận; trả lỗi khi d chưa được xác nhận.
func (s *session) handle(ctx context.Context, q Queue, d amqp.Delivery, process func(context.Context, inbox.Message) error) error {
	err := errInvalidMessageID
	id, _ := uuid.Parse(d.MessageId) // không đọc được thì trả UUID toàn số 0
	valid := id != uuid.Nil()
	if valid {
		traceparent, _ := d.Headers["traceparent"].(string)
		err = process(ctx, inbox.Message{ID: id, Event: d.Exchange, Body: d.Body, Traceparent: traceparent})
	}
	if !valid || errors.Is(err, inbox.ErrDeadLetter) {
		if sendErr := s.deadLetter(q, d); sendErr != nil {
			return fmt.Errorf("chuyển message %q sang dead-letter: %w", d.MessageId, sendErr)
		}
		slog.WarnContext(ctx, "rabbitmq: message đã sang dead-letter",
			"queue", q.Name, "message_id", d.MessageId, "event", d.Exchange, "err", err)
		err = nil
	}
	if err != nil {
		return fmt.Errorf("xử lý message %s: %w", id, err)
	}
	if err := d.Ack(false); err != nil {
		return fmt.Errorf("xác nhận message %q: %w", d.MessageId, s.cause(err))
	}
	return nil
}

// deadLetter gửi bản sao của d sang dead-letter và chờ broker xác nhận. Khai lại
// trước khi gửi, vì broker vẫn xác nhận rồi bỏ message khi queue đã bị xóa. Type
// giữ tên sự kiện, vốn chỉ có ở tên exchange gốc.
func (s *session) deadLetter(q Queue, d amqp.Delivery) error {
	if err := s.runSteps(s.deadLetterSteps(q)...); err != nil {
		return err
	}
	confirm, err := s.ch.PublishWithDeferredConfirm(deadLetterName(q), "", false, false, amqp.Publishing{
		Headers:         d.Headers,
		ContentType:     d.ContentType,
		ContentEncoding: d.ContentEncoding,
		DeliveryMode:    amqp.Persistent,
		MessageId:       d.MessageId,
		Timestamp:       d.Timestamp,
		Type:            d.Exchange,
		Body:            d.Body,
	})
	if err != nil {
		return s.cause(err)
	}
	if !confirm.Wait() {
		return s.cause(errNacked)
	}
	return nil
}
