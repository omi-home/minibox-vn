package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// connectTimeout chặn trên cho việc nối và bắt tay, kể cả khi ctx không có hạn.
	connectTimeout = 5 * time.Second
	// closeTimeout chặn trên cho việc chờ broker đáp lời đóng kết nối.
	closeTimeout = time.Second
)

var errInvalidURL = errors.New("rabbitmq: địa chỉ broker không hợp lệ")

// session là một kết nối cùng channel đã bật publisher confirm.
type session struct {
	socket   net.Conn
	conn     *amqp.Connection
	ch       *amqp.Channel
	closed   chan *amqp.Error // lý do channel hoặc kết nối bị đóng
	declared map[string]bool  // exchange đã khai trên kết nối này
}

// connect nối tới url và mở channel, trong thời hạn của ctx và connectTimeout.
func connect(ctx context.Context, url string) (*session, error) {
	// Lỗi phân tích có thể chép lại mật khẩu trong url nên không được bọc.
	if _, err := amqp.ParseURI(url); err != nil {
		return nil, errInvalidURL
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	var stop func() bool

	s := &session{closed: make(chan *amqp.Error, 1), declared: map[string]bool{}}
	conn, err := amqp.DialConfig(url, amqp.Config{Dial: func(network, addr string) (net.Conn, error) {
		socket, err := new(net.Dialer).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		s.socket = socket
		stop = context.AfterFunc(ctx, func() { socket.Close() })
		return socket, nil
	}})
	if err == nil {
		s.conn = conn
		err = s.openChannel()
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("rabbitmq: nối broker: %w", err)
	}
	stop() // không gọi khi lỗi, để cancel đóng socket
	return s, nil
}

// openChannel mở channel và bật publisher confirm.
func (s *session) openChannel() error {
	ch, err := s.conn.Channel()
	if err != nil {
		return err
	}
	s.ch = ch
	ch.NotifyClose(s.closed)
	return ch.Confirm(false)
}

// cause trả lý do channel bị đóng, hoặc err khi không có lý do; mỗi lý do chỉ
// đọc được một lần. amqp091 báo message đang chờ là nack khi channel đóng, nên
// phải phân biệt ở đây.
func (s *session) cause(err error) error {
	select {
	case closed := <-s.closed:
		if closed != nil {
			return closed
		}
	default:
	}
	return err
}

// isRejection báo cáo broker từ chối một lệnh (lỗi mức channel), khác với mất
// kết nối.
func isRejection(err error) bool {
	var e *amqp.Error
	return errors.As(err, &e) && e.Server && e.Recover
}
