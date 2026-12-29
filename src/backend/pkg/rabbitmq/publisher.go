// Package rabbitmq nối outbox với RabbitMQ.
package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"minibox/pkg/outbox"
)

var errNacked = errors.New("rabbitmq: broker không nhận message")

// Publisher gửi sự kiện của outbox sang RabbitMQ, mỗi tên sự kiện một exchange
// fanout bền trùng tên. Publisher tự nối khi cần, và nối lại ở lần gọi sau khi
// kết nối hỏng. Dùng được từ nhiều goroutine; các lời gọi chạy lần lượt.
type Publisher struct {
	url    string
	events []string

	mu      sync.Mutex
	session *session // nil khi chưa nối
}

var _ outbox.Publisher = (*Publisher)(nil)

// NewPublisher tạo Publisher tới broker ở url mà chưa nối; events là các sự
// kiện mà Declare khai exchange. url sai thì Publish và Declare trả lỗi.
func NewPublisher(url string, events ...string) *Publisher {
	return &Publisher{url: url, events: events}
}

// Publish gửi m tới exchange trùng tên sự kiện và chờ broker xác nhận theo ctx.
// Lỗi bọc outbox.ErrUnavailable khi không nối được, mất kết nối hoặc hết hạn
// chờ; lỗi khác nghĩa là broker từ chối riêng message này.
func (p *Publisher) Publish(ctx context.Context, m outbox.Message) error {
	return p.do(ctx, func(s *session) error {
		if err := s.declare(m.Event); err != nil {
			return err
		}
		return s.publish(m)
	})
}

// Declare khai exchange cho mọi sự kiện của Publisher, để phía nhận gắn queue
// được trước khi có message đầu tiên. Dừng ở lỗi đầu tiên; lỗi phân loại như
// Publish.
func (p *Publisher) Declare(ctx context.Context) error {
	return p.do(ctx, func(s *session) error {
		for _, event := range p.events {
			if err := s.declare(event); err != nil {
				return err
			}
		}
		return nil
	})
}

// Close đóng kết nối đang mở, nếu có. Gọi nhiều lần được; Publish sau Close sẽ
// nối lại.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.disconnect(); err != nil {
		return fmt.Errorf("rabbitmq: đóng kết nối: %w", err)
	}
	return nil
}

// do chạy op trên kết nối đang mở, hoặc nối mới. ctx hủy thì socket bị đóng, vì
// các lệnh của amqp091 không nhận ctx. Broker đóng channel khi từ chối một lệnh,
// nên lần gọi sau thấy channel đã đóng thì nối mới.
func (p *Publisher) do(ctx context.Context, op func(*session) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session != nil && p.session.ch.IsClosed() {
		_ = p.disconnect()
	}
	if p.session == nil {
		s, err := connect(ctx, p.url)
		if err != nil {
			return fmt.Errorf("%w: %w", outbox.ErrUnavailable, err)
		}
		p.session = s
	}

	s := p.session
	stop := context.AfterFunc(ctx, func() { s.socket.Close() })
	defer stop()
	err := op(s)
	if err == nil {
		return nil
	}
	if errors.Is(err, errNacked) {
		return err
	}
	if isRejection(err) {
		return fmt.Errorf("rabbitmq: broker từ chối: %w", err)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return fmt.Errorf("%w: %w", outbox.ErrUnavailable, err)
}

// disconnect đóng và bỏ kết nối hiện có; kết nối đã đóng sẵn không phải là lỗi.
func (p *Publisher) disconnect() error {
	if p.session == nil {
		return nil
	}
	conn := p.session.conn
	p.session = nil
	if err := conn.CloseDeadline(time.Now().Add(closeTimeout)); err != nil && !errors.Is(err, amqp.ErrClosed) {
		return err
	}
	return nil
}

// declare khai exchange của event một lần trên mỗi kết nối.
func (s *session) declare(event string) error {
	if s.declared[event] {
		return nil
	}
	if err := s.ch.ExchangeDeclare(event, amqp.ExchangeFanout, true, false, false, false, nil); err != nil {
		return fmt.Errorf("khai exchange %s: %w", event, s.cause(err))
	}
	s.declared[event] = true
	return nil
}

// publish gửi m và chờ xác nhận; trả errNacked khi không được xác nhận. Lần chờ
// kết thúc theo ctx của do, vì socket đóng thì amqp091 bỏ mọi xác nhận đang chờ.
func (s *session) publish(m outbox.Message) error {
	confirm, err := s.ch.PublishWithDeferredConfirm(m.Event, "", false, false, amqp.Publishing{
		Headers:      amqp.Table{"traceparent": m.Traceparent},
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    m.ID.String(),
		Body:         m.Body,
	})
	if err != nil {
		return err
	}
	if !confirm.Wait() {
		return s.cause(errNacked)
	}
	return nil
}
