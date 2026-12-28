//go:build rabbitmq

package rabbitmq

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"golang.org/x/sync/errgroup"

	"minibox/internal/pgtest"
	"minibox/internal/testwait"
	"minibox/pkg/httpx"
	"minibox/pkg/migrate"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
	"minibox/services/identity/database"

	"uuid"
)

const (
	// testWait chặn trên cho mọi lần chờ, để test hỏng thay vì treo.
	testWait = 30 * time.Second
	// promptly là hạn cho việc phải dừng ngay; ngắn hơn hạn heartbeat 30 giây
	// của amqp091, vốn cũng cắt một kết nối bị nghẽn.
	promptly = 5 * time.Second

	testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
)

// broker là kết nối riêng của test tới RabbitMQ thật, tách khỏi Publisher.
type broker struct {
	url  string
	conn *amqp.Connection
}

func newBroker(t *testing.T) *broker {
	t.Helper()
	addr := os.Getenv("TEST_RABBITMQ_URL")
	if addr == "" {
		t.Fatal("thiếu TEST_RABBITMQ_URL")
	}
	conn, err := amqp.Dial(addr)
	if err != nil {
		t.Fatalf("nối RabbitMQ của test: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &broker{url: addr, conn: conn}
}

// do chạy fn trên một channel mới, vì broker đóng channel khi một lệnh lỗi.
func (b *broker) do(fn func(ch *amqp.Channel) error) error {
	ch, err := b.conn.Channel()
	if err != nil {
		return err
	}
	defer func() { _ = ch.Close() }()
	return fn(ch)
}

func (b *broker) must(t *testing.T, fn func(ch *amqp.Channel) error) {
	t.Helper()
	if err := b.do(fn); err != nil {
		t.Fatal(err)
	}
}

// exchange trả một tên exchange chưa dùng, xóa khi test xong.
func (b *broker) exchange(t *testing.T) string {
	t.Helper()
	name := "rabbitmqtest." + rand.Text() + ".v1"
	t.Cleanup(func() {
		if err := b.do(func(ch *amqp.Channel) error { return ch.ExchangeDelete(name, false, false) }); err != nil {
			t.Errorf("xóa exchange: %v", err)
		}
	})
	return name
}

// bind tạo một queue riêng gắn vào exchange đã có, xóa khi test xong.
func (b *broker) bind(t *testing.T, exchange string, args amqp.Table) string {
	t.Helper()
	name := "rabbitmqtest." + rand.Text()
	t.Cleanup(func() {
		if err := b.do(func(ch *amqp.Channel) error {
			_, err := ch.QueueDelete(name, false, false, false)
			return err
		}); err != nil {
			t.Errorf("xóa queue: %v", err)
		}
	})
	b.must(t, func(ch *amqp.Channel) error {
		if _, err := ch.QueueDeclare(name, true, false, false, false, args); err != nil {
			return err
		}
		return ch.QueueBind(name, "", exchange, false, nil)
	})
	return name
}

// drain lấy hết message trong queue. Message đã được xác nhận thì chắc chắn
// nằm trong queue nên không cần chờ.
func (b *broker) drain(t *testing.T, queue string) []amqp.Delivery {
	t.Helper()
	var got []amqp.Delivery
	b.must(t, func(ch *amqp.Channel) error {
		for {
			d, ok, err := ch.Get(queue, true)
			if err != nil || !ok {
				return err
			}
			got = append(got, d)
		}
	})
	return got
}

// wantMessages kiểm queue có đúng các message want, theo thứ tự.
func (b *broker) wantMessages(t *testing.T, queue string, want ...outbox.Message) {
	t.Helper()
	got := b.drain(t, queue)
	if len(got) != len(want) {
		t.Fatalf("queue có %d message, muốn %d", len(got), len(want))
	}
	for i, d := range got {
		if d.MessageId != want[i].ID.String() || string(d.Body) != string(want[i].Body) || d.Exchange != want[i].Event {
			t.Errorf("message %d = %s %s từ %s, muốn %s %s từ %s", i,
				d.MessageId, d.Body, d.Exchange, want[i].ID, want[i].Body, want[i].Event)
		}
		if d.Headers["traceparent"] != want[i].Traceparent || len(d.Headers) != 1 {
			t.Errorf("header %d = %v, muốn chỉ traceparent %s", i, d.Headers, want[i].Traceparent)
		}
		if d.ContentType != "application/json" || d.DeliveryMode != amqp.Persistent {
			t.Errorf("message %d: ContentType %q, DeliveryMode %d, muốn application/json và bền",
				i, d.ContentType, d.DeliveryMode)
		}
	}
}

// wantFanout kiểm exchange đã có và là fanout, bền, không tự xóa: broker từ
// chối khai lại một exchange với thuộc tính khác.
func (b *broker) wantFanout(t *testing.T, exchange string) {
	t.Helper()
	if err := b.do(func(ch *amqp.Channel) error {
		return ch.ExchangeDeclarePassive(exchange, amqp.ExchangeFanout, true, false, false, false, nil)
	}); err != nil {
		t.Errorf("exchange %s chưa có: %v", exchange, err)
		return
	}
	if err := b.do(func(ch *amqp.Channel) error {
		return ch.ExchangeDeclare(exchange, amqp.ExchangeFanout, true, false, false, false, nil)
	}); err != nil {
		t.Errorf("exchange %s không phải fanout bền: %v", exchange, err)
	}
}

// declareDirect khai exchange khác kiểu với kiểu Publisher dùng.
func (b *broker) declareDirect(t *testing.T, exchange string) {
	t.Helper()
	b.must(t, func(ch *amqp.Channel) error {
		return ch.ExchangeDeclare(exchange, amqp.ExchangeDirect, true, false, false, false, nil)
	})
}

func newPublisher(t *testing.T, url string, events ...string) *Publisher {
	t.Helper()
	p := NewPublisher(url, events...)
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func message(event, name string) outbox.Message {
	return outbox.Message{ID: uuid.NewV7(), Event: event, Body: []byte(`{"name":"` + name + `"}`), Traceparent: testTraceparent}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

func mustDeclare(t *testing.T, p *Publisher) {
	t.Helper()
	if err := p.Declare(testContext(t)); err != nil {
		t.Fatalf("Declare: %v", err)
	}
}

func mustPublish(t *testing.T, p *Publisher, messages ...outbox.Message) {
	t.Helper()
	for _, m := range messages {
		if err := p.Publish(testContext(t), m); err != nil {
			t.Fatalf("Publish %s: %v", m.Body, err)
		}
	}
}

// wantRejected kiểm err là broker từ chối (mã code), không phải mất kết nối.
func wantRejected(t *testing.T, err error, code int) {
	t.Helper()
	var e *amqp.Error
	if errors.Is(err, outbox.ErrUnavailable) || !errors.As(err, &e) || e.Code != code {
		t.Errorf("err = %v, muốn lỗi %d và không phải ErrUnavailable", err, code)
	}
}

// proxy chuyển tiếp TCP tới broker, để test cắt hoặc làm nghẽn kết nối.
type proxy struct {
	url string

	mu      sync.Mutex
	conns   []net.Conn
	frozen  bool
	dropped chan struct{} // nhận tín hiệu khi nuốt dữ liệu broker gửi về
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal("TEST_RABBITMQ_URL không hợp lệ")
	}
	upstream := u.Host
	if u.Port() == "" {
		upstream = net.JoinHostPort(u.Hostname(), "5672")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u.Host = l.Addr().String()
	p := &proxy{url: u.String(), dropped: make(chan struct{}, 1)}
	t.Cleanup(func() {
		_ = l.Close()
		p.cut()
	})
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", upstream)
			if err != nil {
				client.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, client, server)
			p.mu.Unlock()
			go func() {
				_, _ = io.Copy(server, client)
				server.Close()
			}()
			go func() {
				_, _ = io.Copy(&replies{proxy: p, client: client}, server)
				client.Close()
			}()
		}
	}()
	return p
}

// replies ghi dữ liệu của broker về client, hoặc nuốt khi proxy bị nghẽn.
type replies struct {
	proxy  *proxy
	client net.Conn
}

func (r *replies) Write(b []byte) (int, error) {
	r.proxy.mu.Lock()
	frozen := r.proxy.frozen
	r.proxy.mu.Unlock()
	if !frozen {
		return r.client.Write(b)
	}
	select {
	case r.proxy.dropped <- struct{}{}:
	default:
	}
	return len(b), nil
}

func (p *proxy) freeze(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frozen = on
}

// cut đóng mọi kết nối đang đi qua proxy.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

// cutAndWait cắt kết nối của pub rồi chờ pub nhận ra.
func (p *proxy) cutAndWait(t *testing.T, pub *Publisher) {
	t.Helper()
	conn, ch := pub.session.conn, pub.session.ch
	p.cut()
	testwait.Until(t, testWait, "kết nối của Publisher đóng", func() bool { return conn.IsClosed() && ch.IsClosed() })
}

func TestPublishDeliversMessage(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	queue := b.bind(t, event, nil)

	first, second := message(event, "Ánh"), message(event, "Đức")
	mustPublish(t, p, first, second)
	b.wantMessages(t, queue, first, second)
}

func TestPublishDeclaresExchange(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	mustPublish(t, newPublisher(t, b.url), message(event, "Ánh"))
	b.wantFanout(t, event)
}

func TestDeclareCreatesEveryExchange(t *testing.T) {
	b := newBroker(t)
	events := []string{b.exchange(t), b.exchange(t)}
	p := newPublisher(t, b.url, events...)
	mustDeclare(t, p)
	for _, event := range events {
		b.wantFanout(t, event)
	}
	mustDeclare(t, p)
}

func TestDeclareReturnsRejection(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	b.declareDirect(t, event)
	wantRejected(t, newPublisher(t, b.url, event).Declare(testContext(t)), amqp.PreconditionFailed)
}

func TestUnreachableBrokerIsUnavailableWithoutPassword(t *testing.T) {
	const password = "mat-khau-bi-mat"
	b := newBroker(t)
	wrongPassword, err := url.Parse(b.url)
	if err != nil {
		t.Fatal("TEST_RABBITMQ_URL không hợp lệ")
	}
	wrongPassword.User = url.UserPassword(wrongPassword.User.Username(), password)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := l.Addr().String()
	_ = l.Close()

	for _, c := range []struct{ name, url string }{
		{"cổng không ai nghe", "amqp://identity:" + password + "@" + closedPort + "/"},
		{"sai mật khẩu", wrongPassword.String()},
		{"mật khẩu chưa mã hóa", "amqp://identity:" + password + "/x@127.0.0.1:5672/"},
		{"sai giao thức", "http://identity:" + password + "@127.0.0.1:5672/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPublisher(t, c.url, "identity.AccountRegistered.v1")
			for name, err := range map[string]error{
				"Publish": p.Publish(testContext(t), message("identity.AccountRegistered.v1", "Ánh")),
				"Declare": p.Declare(testContext(t)),
			} {
				if !errors.Is(err, outbox.ErrUnavailable) {
					t.Errorf("%s = %v, muốn ErrUnavailable", name, err)
				} else if strings.Contains(err.Error(), password) {
					t.Errorf("lỗi của %s chứa mật khẩu", name)
				}
			}
		})
	}
}

func TestSilentBrokerIsUnavailable(t *testing.T) {
	// Kernel nhận kết nối nhưng không ai trả lời bắt tay; ctx không có hạn.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	p := NewPublisher("amqp://"+l.Addr().String()+"/", "identity.AccountRegistered.v1")
	done := make(chan error, 1)
	go func() { done <- p.Declare(context.Background()) }()
	select {
	case err := <-done:
		if !errors.Is(err, outbox.ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Declare = %v, muốn ErrUnavailable vì hết hạn", err)
		}
	case <-time.After(testWait):
		t.Fatal("Declare treo khi broker không trả lời")
	}
}

func TestPublishReconnectsAfterConnectionLoss(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	link := newProxy(t, b.url)
	p := newPublisher(t, link.url, event)
	mustDeclare(t, p)
	queue := b.bind(t, event, nil)
	first, second := message(event, "Ánh"), message(event, "Đức")
	mustPublish(t, p, first)

	link.cutAndWait(t, p)
	mustPublish(t, p, second)
	b.wantMessages(t, queue, first, second)
}

func TestPublishStopsWaitingWhenContextEnds(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	link := newProxy(t, b.url)
	p := newPublisher(t, link.url, event)
	mustDeclare(t, p)
	queue := b.bind(t, event, nil)

	for _, c := range []struct {
		name string
		call func(ctx context.Context) error
	}{
		{"chờ xác nhận", func(ctx context.Context) error { return p.Publish(ctx, message(event, "Ánh")) }},
		{"chờ khai exchange", func(ctx context.Context) error { return p.Publish(ctx, message(b.exchange(t), "Ánh")) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			mustDeclare(t, p)
			link.freeze(true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- c.call(ctx) }()
			select {
			case <-link.dropped: // broker đã trả lời nhưng Publisher không nhận được
			case <-time.After(testWait):
				t.Fatal("broker không trả lời")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, outbox.ErrUnavailable) || !errors.Is(err, context.Canceled) {
					t.Errorf("Publish = %v, muốn ErrUnavailable vì ctx hủy", err)
				}
			case <-time.After(promptly):
				t.Fatal("Publish không trả về khi ctx hủy")
			}

			link.freeze(false)
			b.drain(t, queue)
			next := message(event, "Đức")
			mustPublish(t, p, next)
			b.wantMessages(t, queue, next)
		})
	}
}

func TestPublishKeepsConnectionAfterItsContextEnds(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	before := p.session
	// Relay hủy ctx riêng của từng message ngay sau khi gửi xong.
	for range 20 {
		ctx, cancel := context.WithCancel(testContext(t))
		err := p.Publish(ctx, message(event, "Ánh"))
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
	if p.session != before {
		t.Error("Publisher đã nối lại, muốn dùng một kết nối")
	}
}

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

func TestPublishRejectedByMismatchedExchange(t *testing.T) {
	b := newBroker(t)
	bad, good := b.exchange(t), b.exchange(t)
	b.declareDirect(t, bad)
	badQueue := b.bind(t, bad, nil)
	p := newPublisher(t, b.url, good)
	mustDeclare(t, p)
	goodQueue := b.bind(t, good, nil)

	err := p.Publish(testContext(t), message(bad, "Ánh"))
	wantRejected(t, err, amqp.PreconditionFailed)
	if err != nil && !strings.Contains(err.Error(), "khai exchange "+bad) {
		t.Errorf("err = %v, muốn nêu bước khai exchange", err)
	}
	m := message(good, "Đức")
	mustPublish(t, p, m)
	b.wantMessages(t, badQueue)
	b.wantMessages(t, goodQueue, m)
}

func TestPublishRedeclaresDeletedExchange(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	b.must(t, func(ch *amqp.Channel) error { return ch.ExchangeDelete(event, false, false) })

	// Broker đóng channel sau khi nhận message, không gửi nack.
	wantRejected(t, p.Publish(testContext(t), message(event, "Ánh")), amqp.NotFound)
	mustPublish(t, p, message(event, "Đức"))
	b.wantFanout(t, event)
}

func TestPublishNackedByFullQueue(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	queue := b.bind(t, event, amqp.Table{"x-max-length": 1, "x-overflow": "reject-publish"})
	first := message(event, "Ánh")
	mustPublish(t, p, first)
	before := p.session

	err := p.Publish(testContext(t), message(event, "Đức"))
	if !errors.Is(err, errNacked) || errors.Is(err, outbox.ErrUnavailable) {
		t.Errorf("Publish = %v, muốn errNacked và không phải ErrUnavailable", err)
	}
	if p.session != before {
		t.Error("nack làm mất kết nối, muốn giữ nguyên")
	}
	b.wantMessages(t, queue, first)
}

func TestClosedSessionReturnsError(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	s := p.session
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(message(event, "Ánh")); !errors.Is(err, amqp.ErrClosed) {
		t.Errorf("publish = %v, muốn ErrClosed", err)
	}
	if err := s.openChannel(); !errors.Is(err, amqp.ErrClosed) {
		t.Errorf("openChannel = %v, muốn ErrClosed", err)
	}
}

func TestPublisherIsSafeForConcurrentUse(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	mustDeclare(t, newPublisher(t, b.url, event))
	queue := b.bind(t, event, nil)
	link := newProxy(t, b.url)
	p := newPublisher(t, link.url, event)

	ctx := testContext(t)
	var g errgroup.Group
	var want []string
	for range 20 {
		m := message(event, "Ánh")
		want = append(want, m.ID.String())
		g.Go(func() error { return p.Publish(ctx, m) })
		g.Go(func() error { return p.Declare(ctx) })
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range b.drain(t, queue) {
		got = append(got, d.MessageId)
	}
	link.mu.Lock()
	defer link.mu.Unlock()
	if n := len(link.conns) / 2; n != 1 {
		t.Errorf("Publisher mở %d kết nối, muốn 1", n)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("queue có %v, muốn %v", got, want)
	}
}

func TestClose(t *testing.T) {
	b := newBroker(t)
	event := b.exchange(t)
	wantClosed := func(t *testing.T, p *Publisher) {
		t.Helper()
		if err := p.Close(); err != nil {
			t.Errorf("Close = %v, muốn nil", err)
		}
	}
	t.Run("chưa nối", func(t *testing.T) { wantClosed(t, NewPublisher(b.url)) })
	t.Run("đang nối", func(t *testing.T) {
		p := newPublisher(t, b.url, event)
		mustDeclare(t, p)
		conn := p.session.conn
		wantClosed(t, p)
		if !conn.IsClosed() {
			t.Error("kết nối còn mở sau Close")
		}
		wantClosed(t, p)
	})
	t.Run("kết nối đã mất", func(t *testing.T) {
		link := newProxy(t, b.url)
		p := newPublisher(t, link.url, event)
		mustDeclare(t, p)
		link.cutAndWait(t, p)
		wantClosed(t, p)
	})
	t.Run("broker không đáp", func(t *testing.T) {
		link := newProxy(t, b.url)
		p := newPublisher(t, link.url, event)
		mustDeclare(t, p)
		conn := p.session.conn
		link.freeze(true)
		done := make(chan error, 1)
		go func() { done <- p.Close() }()
		select {
		case err := <-done:
			if err == nil || !strings.HasPrefix(err.Error(), "rabbitmq: đóng kết nối: ") {
				t.Errorf("Close = %v, muốn lỗi đóng kết nối", err)
			}
		case <-time.After(closeTimeout + promptly):
			t.Fatal("Close treo khi broker không đáp")
		}
		if !conn.IsClosed() {
			t.Error("kết nối còn mở sau Close")
		}
	})
}

func TestRelaySendsStoredEvents(t *testing.T) {
	b := newBroker(t)
	ctx := testContext(t)
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	event := b.exchange(t)
	p := newPublisher(t, b.url, event)
	mustDeclare(t, p)
	queue := b.bind(t, event, nil)
	tx := uow.New(pool)
	for _, name := range []string{"Ánh", "Đức"} {
		if err := tx.Do(httpx.WithTraceparent(ctx, testTraceparent), func(ctx context.Context) error {
			return outbox.Add(ctx, event, map[string]string{"name": name})
		}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := pool.Query(ctx, `SELECT id, event_name, body, traceparent FROM outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var want []outbox.Message
	for rows.Next() {
		var m outbox.Message
		if err := rows.Scan(&m.ID, &m.Event, &m.Body, &m.Traceparent); err != nil {
			t.Fatal(err)
		}
		want = append(want, m)
	}
	if err := rows.Err(); err != nil || len(want) != 2 {
		t.Fatalf("outbox có %d dòng, %v, muốn 2", len(want), err)
	}

	if sent, err := outbox.NewRelay(tx, p).SendBatch(ctx); err != nil || sent != 2 {
		t.Fatalf("SendBatch = %d, %v, muốn 2, nil", sent, err)
	}
	b.wantMessages(t, queue, want...)
	var waiting int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE sent_at IS NULL`).Scan(&waiting); err != nil || waiting != 0 {
		t.Errorf("còn %d dòng chưa gửi, %v, muốn 0", waiting, err)
	}
}
