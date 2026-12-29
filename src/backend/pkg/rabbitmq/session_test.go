//go:build rabbitmq

package rabbitmq

import (
	"errors"
	"fmt"
	"io"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestIsRejection(t *testing.T) {
	refused := &amqp.Error{Code: amqp.PreconditionFailed, Server: true, Recover: true}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"broker từ chối một lệnh", refused, true},
		{"lỗi từ chối được bọc", fmt.Errorf("khai exchange: %w", refused), true},
		{"broker khởi động lại", &amqp.Error{Code: amqp.ConnectionForced, Server: true}, false},
		{"lỗi do thư viện tự tạo", &amqp.Error{Code: amqp.PreconditionFailed, Recover: true}, false},
		{"channel đã đóng", amqp.ErrClosed, false},
		{"không phải lỗi AMQP", io.EOF, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := isRejection(c.err); got != c.want {
				t.Errorf("isRejection(%v) = %v, muốn %v", c.err, got, c.want)
			}
		})
	}
}

func TestCauseKeepsErrorWhenClosedWithoutReason(t *testing.T) {
	s := &session{closed: make(chan *amqp.Error)}
	close(s.closed)
	if err := s.cause(errNacked); err != errNacked { //nolint:errorlint // so đúng giá trị, không chấp nhận lỗi bọc
		t.Errorf("cause = %#v, muốn đúng errNacked", err)
	}
}

func TestOpenChannelReportsClosedConnection(t *testing.T) {
	s, err := connect(testContext(t), newBroker(t).url)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.openChannel(); !errors.Is(err, amqp.ErrClosed) {
		t.Errorf("openChannel = %v, muốn ErrClosed", err)
	}
}
