//go:build rabbitmq

package rabbitmq

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/inbox"
	"minibox/pkg/migrate"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
	sampledb "minibox/templates/service/database"

	"uuid"
)

var errProcess = errors.New("xử lý lỗi")

// queue trả một Queue chưa dùng nghe events; queue và dead-letter bị xóa khi
// test xong.
func (b *broker) queue(t *testing.T, events ...string) Queue {
	t.Helper()
	q := Queue{Name: "rabbitmqtest." + rand.Text(), Events: events}
	t.Cleanup(func() {
		if err := b.do(func(ch *amqp.Channel) error {
			_, err := ch.QueueDelete(q.Name, false, false, false)
			_, deadErr := ch.QueueDelete(q.Name+".dead-letter", false, false, false)
			return errors.Join(err, deadErr, ch.ExchangeDelete(q.Name+".dead-letter", false, false))
		}); err != nil {
			t.Errorf("xóa queue: %v", err)
		}
	})
	return q
}

// events khai n exchange như phía gửi làm và trả tên của chúng.
func (b *broker) events(t *testing.T, n int) []string {
	t.Helper()
	var names []string
	for range n {
		names = append(names, b.exchange(t))
	}
	mustDeclare(t, newPublisher(t, b.url, names...))
	return names
}

// call là một lần process được gọi; test trả kết quả qua reply.
type call struct {
	message inbox.Message
	reply   chan error
}

// consumer là một Consume đang chạy, mà mỗi lần gọi process chờ test trả lời.
type consumer struct {
	calls  chan call
	cancel context.CancelFunc
	done   chan struct{}
}

// startConsumer chạy Consume với process chờ test trả lời; dừng khi test xong.
func startConsumer(t *testing.T, url string, q Queue) *consumer {
	t.Helper()
	calls := make(chan call)
	c := runConsumer(t, url, q, func(ctx context.Context, m inbox.Message) error {
		reply := make(chan error, 1)
		select {
		case calls <- call{m, reply}:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case err := <-reply:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	c.calls = calls
	return c
}

// runConsumer chạy Consume với process cho trước; dừng khi test xong.
func runConsumer(t *testing.T, url string, q Queue, process func(context.Context, inbox.Message) error) *consumer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := &consumer{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		Consume(ctx, url, q, process)
	}()
	t.Cleanup(func() { c.stop(t) })
	return c
}

// stop hủy ctx của Consume và kiểm nó trả về ngay.
func (c *consumer) stop(t *testing.T) {
	t.Helper()
	c.cancel()
	select {
	case <-c.done:
	case <-time.After(promptly):
		t.Error("Consume không trả về khi ctx hủy")
	}
}

// next chờ lần gọi process kế tiếp và kiểm message nhận được.
func (c *consumer) next(t *testing.T, want outbox.Message) call {
	t.Helper()
	select {
	case got := <-c.calls:
		if !reflect.DeepEqual(got.message, inbox.Message(want)) {
			t.Fatalf("process nhận %+v, muốn %+v", got.message, want)
		}
		return got
	case <-time.After(testWait):
		t.Fatalf("process không nhận được %s", want.Body)
		return call{}
	}
}

// waitConsuming chờ tới khi queue của q có consumer, tức đã gắn xong exchange.
func (b *broker) waitConsuming(t *testing.T, q Queue) {
	t.Helper()
	testwait.Until(t, testWait, "queue có consumer", func() bool {
		consumers := 0
		err := b.do(func(ch *amqp.Channel) error {
			state, err := ch.QueueDeclarePassive(q.Name, true, false, false, false, nil)
			consumers = state.Consumers
			return err
		})
		return err == nil && consumers == 1
	})
}

// ready trả số message đang chờ giao trong queue.
func (b *broker) ready(t *testing.T, queue string) int {
	t.Helper()
	var n int
	b.must(t, func(ch *amqp.Channel) error {
		state, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
		n = state.Messages
		return err
	})
	return n
}

// waitReady chờ queue có đúng n message chờ giao.
func (b *broker) waitReady(t *testing.T, queue string, n int) {
	t.Helper()
	testwait.Until(t, testWait, "đủ message trong queue "+queue, func() bool { return b.ready(t, queue) == n })
}

// send gửi thẳng p vào exchange, cho các message mà Publisher không tạo ra được.
func (b *broker) send(t *testing.T, exchange string, p amqp.Publishing) {
	t.Helper()
	b.must(t, func(ch *amqp.Channel) error {
		if err := ch.Confirm(false); err != nil {
			return err
		}
		confirm, err := ch.PublishWithDeferredConfirm(exchange, "", false, false, p)
		if err != nil {
			return err
		}
		if !confirm.Wait() {
			return errNacked
		}
		return nil
	})
}

// logs là bộ đệm log an toàn khi Consume ghi song song với test đọc.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// captureLogs chuyển log mặc định sang bộ đệm cho tới hết test.
func captureLogs(t *testing.T) *logs {
	t.Helper()
	l := &logs{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return l
}

func TestConsumeDeliversInOrderOneAtATime(t *testing.T) {
	b := newBroker(t)
	events := b.events(t, 2)
	q := b.queue(t, events...)
	// Lần chạy đầu tạo queue, để hai message đã nằm sẵn khi consumer nối vào.
	first := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	first.stop(t)
	m1, m2 := message(events[0], "Ánh"), message(events[1], "Đức")
	mustPublish(t, newPublisher(t, b.url), m1, m2)

	c := startConsumer(t, b.url, q)
	held := c.next(t, m1)
	if n := b.ready(t, q.Name); n != 1 {
		t.Errorf("queue còn %d message chờ giao khi đang xử lý message đầu, muốn 1", n)
	}
	held.reply <- nil
	c.next(t, m2).reply <- nil

	// Broker từ chối khai lại một queue với thuộc tính khác.
	for _, name := range []string{q.Name, q.Name + ".dead-letter"} {
		b.must(t, func(ch *amqp.Channel) error {
			_, err := ch.QueueDeclare(name, true, false, false, false, nil)
			return err
		})
	}
	b.wantFanout(t, q.Name+".dead-letter")
}

// TestConsumeCancelReturnsUnackedMessage cũng kiểm message đã xử lý xong thì bị
// xóa: message sau chỉ được giao khi message trước đã xác nhận.
func TestConsumeCancelReturnsUnackedMessage(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	c := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	done, held := message(event, "Ánh"), message(event, "Đức")
	mustPublish(t, newPublisher(t, b.url), done, held)

	c.next(t, done).reply <- nil
	c.next(t, held)
	c.stop(t)
	b.waitReady(t, q.Name, 1)
	b.wantMessages(t, q.Name, held)
	b.wantMessages(t, q.Name+".dead-letter")
}

func TestConsumeDeadLettersWholeMessage(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	captured := captureLogs(t)
	c := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	bad, next := message(event, "Ánh"), message(event, "Đức")
	sentAt := time.Unix(1_800_000_000, 0)
	b.send(t, event, amqp.Publishing{
		Headers:         amqp.Table{"traceparent": testTraceparent, "tenant": "Đức"},
		ContentType:     "application/json",
		ContentEncoding: "utf-8",
		MessageId:       bad.ID.String(),
		Timestamp:       sentAt,
		Body:            bad.Body,
	})
	mustPublish(t, newPublisher(t, b.url), next)

	c.next(t, bad).reply <- errors.Join(inbox.ErrDeadLetter, errProcess)
	c.next(t, next) // message đầu đã xác nhận nên bản sao đã ở dead-letter
	got := b.drain(t, q.Name+".dead-letter")
	if len(got) != 1 {
		t.Fatalf("dead-letter có %d message, muốn 1", len(got))
	}
	d := got[0]
	if d.MessageId != bad.ID.String() || string(d.Body) != string(bad.Body) || d.Type != event {
		t.Errorf("dead-letter = %s %s loại %q, muốn %s %s loại %q", d.MessageId, d.Body, d.Type, bad.ID, bad.Body, event)
	}
	if want := (amqp.Table{"traceparent": testTraceparent, "tenant": "Đức"}); !reflect.DeepEqual(d.Headers, want) {
		t.Errorf("header = %v, muốn %v", d.Headers, want)
	}
	if d.ContentType != "application/json" || d.ContentEncoding != "utf-8" || !d.Timestamp.Equal(sentAt) || d.DeliveryMode != amqp.Persistent {
		t.Errorf("thuộc tính = %q %q %v %d, muốn giữ nguyên và bền", d.ContentType, d.ContentEncoding, d.Timestamp, d.DeliveryMode)
	}
	out := captured.String()
	for _, want := range []string{q.Name, bad.ID.String(), event, errProcess.Error()} {
		if !strings.Contains(out, want) {
			t.Errorf("log = %q, muốn có %q", out, want)
		}
	}
	if strings.Contains(out, "Ánh") {
		t.Errorf("log = %q, không được có body", out)
	}
}

func TestConsumeDeadLettersInvalidMessageID(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	c := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	for _, tc := range []struct{ name, id string }{
		{"trống", ""},
		{"không phải UUID", "đơn-hàng-1"},
		{"sai ký tự cuối", "01900000-0000-7000-8000-00000000000g"},
		{"toàn số 0", "00000000-0000-0000-0000-000000000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.send(t, event, amqp.Publishing{MessageId: tc.id, Body: []byte("Ánh")})
			next := message(event, "Đức")
			mustPublish(t, newPublisher(t, b.url), next)
			c.next(t, next).reply <- nil // message sai id không tới process
			got := b.drain(t, q.Name+".dead-letter")
			if len(got) != 1 || got[0].MessageId != tc.id || string(got[0].Body) != "Ánh" {
				t.Errorf("dead-letter = %+v, muốn một message id %q", got, tc.id)
			}
		})
	}
}

// TestConsumeKeepsMessageUntilDeadLettered cho việc chuyển hỏng lần đầu: message
// phải được giao lại thay vì mất.
func TestConsumeKeepsMessageUntilDeadLettered(t *testing.T) {
	for _, tc := range []struct {
		name string
		// block làm việc chuyển hỏng và trả hàm gỡ.
		block func(t *testing.T, b *broker, deadLetter string) (unblock func())
		want  string // lỗi phải có trong log
	}{
		{"broker không xác nhận", func(t *testing.T, b *broker, deadLetter string) func() {
			t.Helper()
			full := b.bind(t, deadLetter, amqp.Table{"x-max-length": 1, "x-overflow": "reject-publish"})
			b.send(t, deadLetter, amqp.Publishing{})
			b.drain(t, deadLetter)
			return func() { b.drain(t, full) }
		}, "sang dead-letter: " + errNacked.Error()},
		{"exchange sai kiểu", func(t *testing.T, b *broker, deadLetter string) func() {
			t.Helper()
			b.must(t, func(ch *amqp.Channel) error { return ch.ExchangeDelete(deadLetter, false, false) })
			b.declareDirect(t, deadLetter)
			return func() {
				b.must(t, func(ch *amqp.Channel) error { return ch.ExchangeDelete(deadLetter, false, false) })
			}
		}, "sang dead-letter: khai exchange "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBroker(t)
			event := b.events(t, 1)[0]
			q := b.queue(t, event)
			deadLetter := q.Name + ".dead-letter"
			captured := captureLogs(t)
			c := startConsumer(t, b.url, q)
			b.waitConsuming(t, q)
			unblock := tc.block(t, b, deadLetter)
			m := message(event, "Ánh")
			mustPublish(t, newPublisher(t, b.url), m)

			c.next(t, m).reply <- inbox.ErrDeadLetter
			testwait.Until(t, testWait, "log chuyển dead-letter lỗi", func() bool {
				return strings.Contains(captured.String(), tc.want)
			})
			unblock()
			c.next(t, m).reply <- inbox.ErrDeadLetter
			next := message(event, "Đức")
			mustPublish(t, newPublisher(t, b.url), next)
			c.next(t, next)
			got := b.drain(t, deadLetter)
			if len(got) == 0 || got[len(got)-1].MessageId != m.ID.String() {
				t.Errorf("dead-letter = %+v, muốn có %s", got, m.ID)
			}
		})
	}
}

func TestConsumeRestoresDeletedDeadLetterQueue(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	c := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	b.must(t, func(ch *amqp.Channel) error {
		_, err := ch.QueueDelete(q.Name+".dead-letter", false, false, false)
		return err
	})
	m, next := message(event, "Ánh"), message(event, "Đức")
	mustPublish(t, newPublisher(t, b.url), m, next)
	c.next(t, m).reply <- inbox.ErrDeadLetter
	c.next(t, next)
	if got := b.drain(t, q.Name+".dead-letter"); len(got) != 1 || got[0].MessageId != m.ID.String() {
		t.Errorf("dead-letter = %+v, muốn có %s", got, m.ID)
	}
}

func TestConsumeRedeliversAfterOtherError(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	c := startConsumer(t, b.url, q)
	b.waitConsuming(t, q)
	m := message(event, "Ánh")
	mustPublish(t, newPublisher(t, b.url), m)
	c.next(t, m).reply <- errProcess
	c.next(t, m).reply <- nil
	b.wantMessages(t, q.Name+".dead-letter")
}

// TestConsumeWaitsForMissingExchange cho các exchange thiếu nằm hai bên exchange
// đã có: sự kiện của exchange đã có không được mất trong lúc chờ, và mỗi lần thử
// ghi một dòng Warn nêu đúng các exchange còn thiếu.
func TestConsumeWaitsForMissingExchange(t *testing.T) {
	b := newBroker(t)
	missing := []string{b.exchange(t), b.exchange(t)}
	existing := b.events(t, 1)[0]
	q := b.queue(t, missing[0], existing, missing[1])
	captured := captureLogs(t)
	c := startConsumer(t, b.url, q)
	p := newPublisher(t, b.url)
	for n := 1; n <= 2; n++ {
		var lines []string
		testwait.Until(t, testWait, "log của lần thử kế tiếp", func() bool {
			lines = strings.Split(strings.TrimSpace(captured.String()), "\n")
			return len(lines) >= n && lines[n-1] != ""
		})
		line := lines[n-1]
		if !strings.Contains(line, "level=WARN") {
			t.Errorf("log = %q, muốn mức Warn", line)
		}
		for _, event := range []string{missing[0], existing, missing[1]} {
			if got := strings.Contains(line, "vào exchange "+event+":"); got == (event == existing) {
				t.Errorf("log lần %d = %q, nêu %s: %v, muốn %v", n, line, event, got, !got)
			}
		}
	}
	early, late := message(existing, "Ánh"), message(missing[0], "Đức")
	mustPublish(t, p, early)
	mustDeclare(t, newPublisher(t, b.url, missing...))
	c.next(t, early).reply <- nil // chỉ nhận khi đã gắn đủ exchange
	mustPublish(t, p, late)
	c.next(t, late).reply <- nil
}

func TestConsumeReconnects(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	link := newProxy(t, b.url)
	c := startConsumer(t, link.url, q)
	b.waitConsuming(t, q)
	p := newPublisher(t, b.url)

	t.Run("mất kết nối khi đang rảnh", func(t *testing.T) {
		link.cut()
		m := message(event, "Ánh")
		mustPublish(t, p, m)
		c.next(t, m).reply <- nil
	})
	t.Run("mất kết nối khi đang xử lý", func(t *testing.T) {
		m := message(event, "Đức")
		mustPublish(t, p, m)
		held := c.next(t, m)
		link.cut()
		b.waitReady(t, q.Name, 1) // broker đã lấy lại message
		held.reply <- nil
		c.next(t, m).reply <- nil
	})
	t.Run("queue bị xóa", func(t *testing.T) {
		b.waitConsuming(t, q)
		b.must(t, func(ch *amqp.Channel) error {
			_, err := ch.QueueDelete(q.Name, false, false, false)
			return err
		})
		b.waitConsuming(t, q)
		m := message(event, "Ánh")
		mustPublish(t, p, m)
		c.next(t, m).reply <- nil
	})
}

// TestConsumeStopsWhenBrokerIsSilent hủy ctx trong lúc Consume chờ broker trả
// lời một lệnh.
func TestConsumeStopsWhenBrokerIsSilent(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	link := newProxy(t, b.url)
	c := startConsumer(t, link.url, q)
	b.waitConsuming(t, q)
	m := message(event, "Ánh")
	mustPublish(t, newPublisher(t, b.url), m)
	held := c.next(t, m)
	link.freeze(true)
	held.reply <- inbox.ErrDeadLetter
	select {
	case <-link.dropped: // broker đã trả lời nhưng Consume không nhận được
	case <-time.After(testWait):
		t.Fatal("broker không trả lời")
	}
	c.stop(t)
	b.waitReady(t, q.Name, 1)
	b.wantMessages(t, q.Name, m)
}

func TestConsumeNamesFailedStep(t *testing.T) {
	b := newBroker(t)
	limited := func(name string) func(ch *amqp.Channel) error {
		return func(ch *amqp.Channel) error {
			_, err := ch.QueueDeclare(name, true, false, false, false, amqp.Table{"x-max-length": 1})
			return err
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(q Queue) func(ch *amqp.Channel) error
		want  func(q Queue) string
	}{
		{"exchange dead-letter sai kiểu", func(q Queue) func(ch *amqp.Channel) error {
			return func(ch *amqp.Channel) error {
				return ch.ExchangeDeclare(q.Name+".dead-letter", amqp.ExchangeDirect, true, false, false, false, nil)
			}
		}, func(q Queue) string { return "khai exchange " + q.Name + ".dead-letter" }},
		{"queue dead-letter khác thuộc tính", func(q Queue) func(ch *amqp.Channel) error { return limited(q.Name + ".dead-letter") },
			func(q Queue) string { return "khai queue " + q.Name + ".dead-letter" }},
		{"queue khác thuộc tính", func(q Queue) func(ch *amqp.Channel) error { return limited(q.Name) },
			func(q Queue) string { return "khai queue " + q.Name + ":" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := b.queue(t, b.events(t, 1)...)
			b.must(t, tc.setup(q))
			healthy, err := consume(testContext(t), b.url, q, nil)
			if healthy || err == nil || !strings.Contains(err.Error(), tc.want(q)) {
				t.Errorf("consume = %v, %v, muốn false và lỗi có %q", healthy, err, tc.want(q))
			}
			wantRejected(t, err, amqp.PreconditionFailed)
		})
	}
	t.Run("queue đang bị giữ riêng", func(t *testing.T) {
		q := b.queue(t, b.events(t, 1)...)
		first := startConsumer(t, b.url, q)
		b.waitConsuming(t, q)
		first.stop(t)
		ch, err := b.conn.Channel()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ch.Close() })
		testwait.Until(t, testWait, "consumer cũ rời queue", func() bool {
			state, err := ch.QueueDeclarePassive(q.Name, true, false, false, false, nil)
			return err == nil && state.Consumers == 0
		})
		if _, err := ch.Consume(q.Name, "", false, true, false, false, nil); err != nil {
			t.Fatal(err)
		}
		_, err = consume(testContext(t), b.url, q, nil)
		wantRejected(t, err, amqp.AccessRefused)
		if err != nil && !strings.Contains(err.Error(), "nhận từ queue "+q.Name) {
			t.Errorf("err = %v, muốn nêu bước nhận", err)
		}
	})
}

// TestConsumeReportsHealth kiểm khi nào khoảng chờ nối lại được về 1 giây.
func TestConsumeReportsHealth(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	type result struct {
		healthy bool
		err     error
	}
	start := func(results ...error) <-chan result {
		ctx := testContext(t)
		done := make(chan result, 1)
		go func() {
			healthy, err := consume(ctx, b.url, q, func(context.Context, inbox.Message) error {
				err := results[0]
				results = results[1:]
				return err
			})
			done <- result{healthy, err}
		}()
		return done
	}

	idle := start()
	b.waitConsuming(t, q)
	b.must(t, func(ch *amqp.Channel) error {
		_, err := ch.QueueDelete(q.Name, false, false, false)
		return err
	})
	if got := <-idle; !got.healthy || !errors.Is(got.err, errDeliveryStopped) {
		t.Errorf("queue bị xóa khi rảnh: %+v, muốn khỏe và errDeliveryStopped", got)
	}

	failing := start(errProcess)
	b.waitConsuming(t, q)
	mustPublish(t, newPublisher(t, b.url), message(event, "Ánh"), message(event, "Đức"))
	if got := <-failing; got.healthy || !errors.Is(got.err, errProcess) {
		t.Errorf("lỗi ở message đầu: %+v, muốn không khỏe và errProcess", got)
	}
	if got := <-start(nil, errProcess); !got.healthy || !errors.Is(got.err, errProcess) {
		t.Errorf("lỗi ở message thứ hai: %+v, muốn khỏe và errProcess", got)
	}
}

func TestConsumerReportsClosedSession(t *testing.T) {
	b := newBroker(t)
	s, err := connect(testContext(t), b.url)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.bind("sample.a", "identity.AccountRegistered.v1"); !errors.Is(err, amqp.ErrClosed) {
		t.Errorf("bind = %v, muốn ErrClosed", err)
	}
	d := amqp.Delivery{Acknowledger: s.ch, MessageId: uuid.NewV7().String()}
	err = s.handle(testContext(t), Queue{Name: "sample.a"}, d, func(context.Context, inbox.Message) error { return nil })
	if !errors.Is(err, amqp.ErrClosed) || !strings.Contains(err.Error(), "xác nhận message") {
		t.Errorf("handle = %v, muốn ErrClosed ở bước xác nhận", err)
	}
}

func TestDeadLetterReportsUnsendableMessage(t *testing.T) {
	b := newBroker(t)
	q := b.queue(t)
	s, err := connect(testContext(t), b.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.conn.Close() })
	d := amqp.Delivery{Headers: amqp.Table{"x": struct{}{}}} // kiểu mà amqp091 không gửi được
	if err := s.deadLetter(q, d); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("deadLetter = %v, muốn lỗi header không gửi được", err)
	}
	b.wantMessages(t, q.Name+".dead-letter")
}

func TestConsumeHidesPassword(t *testing.T) {
	captured := captureLogs(t)
	c := startConsumer(t, "amqp://identity:mat-khau-bi-mat/x@127.0.0.1:5672/", Queue{Name: "sample.a"})
	testwait.Until(t, testWait, "log nối lại", func() bool { return strings.Contains(captured.String(), "retry_in=1s") })
	c.stop(t)
	if out := captured.String(); strings.Contains(out, "mat-khau-bi-mat") || !strings.Contains(out, "sample.a") {
		t.Errorf("log = %q, muốn nêu queue và không có mật khẩu", out)
	}
}

func TestKeepConsumingStopsQuietlyWhenCancelled(t *testing.T) {
	captured := captureLogs(t)
	ctx, cancel := context.WithCancel(testContext(t))
	keepConsuming(ctx, "sample.a", func(context.Context) (bool, error) {
		cancel()
		return false, ctx.Err()
	})
	if out := captured.String(); out != "" {
		t.Errorf("log = %q, muốn không có khi dừng bình thường", out)
	}
}

func TestKeepConsumingBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		captureLogs(t)
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		var got []int
		done := make(chan struct{})
		go func() {
			defer close(done)
			keepConsuming(ctx, "sample.a", func(context.Context) (bool, error) {
				got = append(got, int(time.Since(start).Seconds()))
				return len(got) == 8, errProcess
			})
		}()
		time.AfterFunc(125*time.Second+500*time.Millisecond, cancel)
		<-done
		// Chờ 1, 2, 4, 8, 16, 30, 30 giây; lần thứ tám khỏe nên chờ lại từ 1 giây.
		if want := []int{0, 1, 3, 7, 15, 31, 61, 91, 92, 94, 98, 106, 122}; !slices.Equal(got, want) {
			t.Errorf("chạy lúc %v, muốn %v", got, want)
		}
		if took := time.Since(start); took != 125*time.Second+500*time.Millisecond {
			t.Errorf("trả về sau %v, muốn ngay khi hủy", took)
		}
	})
}

// newSample dựng schema sample đã migrate và trả URL của role sample_app.
func newSample(t *testing.T) string {
	t.Helper()
	ctx := testContext(t)
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(sampledb.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db.AppURL("sample")
}

// openPool mở pool tới url, đóng khi test xong.
func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// newProcessor tạo Processor thật mà handler ghi body vào sample_item rồi trả
// result().
func newProcessor(pool *pgxpool.Pool, event string, result func() error) *inbox.Processor {
	save := func(ctx context.Context, m inbox.Message) error {
		if _, err := uow.Tx(ctx).Exec(ctx, `INSERT INTO sample_item (id, name, created_at, updated_at)
			VALUES ($1, $2, now(), now())`, uuid.NewV7(), string(m.Body)); err != nil {
			return err
		}
		return result()
	}
	return inbox.NewProcessor(uow.New(pool), pool.Ping, map[string]inbox.Handler{event: save})
}

// items trả name của mọi dòng sample_item theo thứ tự ghi.
func items(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(testContext(t), `SELECT name FROM sample_item ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestConsumeWithProcessorWritesOnce(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	pool := openPool(t, newSample(t))
	runConsumer(t, b.url, q, newProcessor(pool, event, func() error { return nil }).Process)
	b.waitConsuming(t, q)
	twice, last := message(event, "Ánh"), message(event, "Đức")
	mustPublish(t, newPublisher(t, b.url), twice, twice, last)

	testwait.Until(t, testWait, "message cuối được ghi", func() bool {
		return slices.Contains(items(t, pool), `{"name":"Đức"}`)
	})
	if got, want := items(t, pool), []string{`{"name":"Ánh"}`, `{"name":"Đức"}`}; !slices.Equal(got, want) {
		t.Errorf("sample_item = %q, muốn %q", got, want)
	}
	b.wantMessages(t, q.Name+".dead-letter")
}

// TestConsumeWithProcessorDeadLettersAfterFiveFailures chạy Processor trong
// synctest, nên các lần chờ 1s, 5s, 30s, 2m trôi qua ngay. Pool và ctx phải tạo
// bên trong synctest, nếu không thời gian giả không trôi.
func TestConsumeWithProcessorDeadLettersAfterFiveFailures(t *testing.T) {
	b := newBroker(t)
	event := b.events(t, 1)[0]
	q := b.queue(t, event)
	url := newSample(t)
	runs := 0
	result := make(chan error, 1)
	runConsumer(t, b.url, q, func(_ context.Context, m inbox.Message) error {
		var err error
		synctest.Test(t, func(t *testing.T) {
			p := newProcessor(openPool(t, url), event, func() error {
				runs++
				return errProcess
			})
			err = p.Process(t.Context(), m)
		})
		result <- err
		return err
	})
	b.waitConsuming(t, q)
	m := message(event, "Ánh")
	mustPublish(t, newPublisher(t, b.url), m)

	select {
	case err := <-result:
		if !errors.Is(err, inbox.ErrDeadLetter) || !errors.Is(err, errProcess) || runs != 5 {
			t.Errorf("Process = %v sau %d lần, muốn ErrDeadLetter sau 5 lần", err, runs)
		}
	case <-time.After(testWait):
		t.Fatal("Processor không trả kết quả")
	}
	b.waitReady(t, q.Name+".dead-letter", 1)
	if got := b.drain(t, q.Name+".dead-letter"); got[0].MessageId != m.ID.String() || string(got[0].Body) != string(m.Body) {
		t.Errorf("dead-letter = %s %s, muốn %s %s", got[0].MessageId, got[0].Body, m.ID, m.Body)
	}
	if got := items(t, openPool(t, url)); len(got) != 0 {
		t.Errorf("sample_item = %q, muốn không có dòng nào", got)
	}
}
