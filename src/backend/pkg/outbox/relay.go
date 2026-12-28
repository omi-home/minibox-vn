package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"minibox/pkg/httpx"
	"minibox/pkg/uow"

	"uuid"
)

const (
	// claimNext khóa dòng tới hạn kế tiếp sau id $1; bỏ qua dòng relay khác đang giữ.
	claimNext = `SELECT id, event_name, body, traceparent, attempt_count FROM outbox
		WHERE sent_at IS NULL AND next_attempt_at <= now() AND id > $1
		ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`

	// markSent và postpone dùng clock_timestamp(): now() là lúc mở transaction,
	// tức trước khi chờ broker.
	markSent = `UPDATE outbox SET sent_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE id = $1`

	postpone = `UPDATE outbox SET attempt_count = attempt_count + 1,
		next_attempt_at = clock_timestamp() + $2::interval, updated_at = clock_timestamp()
		WHERE id = $1`
)

const (
	batchSize      = 50
	publishTimeout = 5 * time.Second
	idleWait       = time.Second
	maxRetryDelay  = 5 * time.Minute  // giữa hai lần gửi một sự kiện
	maxErrorWait   = 30 * time.Second // giữa hai lô khi lô lỗi
)

// ErrUnavailable báo không nối được broker. Publisher bọc lỗi này để relay
// dừng lô mà không tính là một lần gửi lỗi của sự kiện.
var ErrUnavailable = errors.New("outbox: không nối được broker")

// Message là một sự kiện trong outbox được gửi sang broker.
type Message struct {
	// ID là id dòng outbox, cũng là message id để phía nhận khử trùng.
	ID uuid.UUID
	// Event là tên sự kiện; Body là nội dung JSON.
	Event string
	Body  []byte
	// Traceparent là trace W3C của request tạo ra sự kiện.
	Traceparent string
}

// Publisher gửi message sang broker. Publish chỉ trả nil khi broker đã xác nhận.
type Publisher interface {
	Publish(ctx context.Context, m Message) error
}

// Relay gửi sự kiện đã lưu trong outbox qua Publisher. Một sự kiện có thể được
// gửi hai lần khi tiến trình dừng giữa lúc broker xác nhận và lúc commit.
type Relay struct {
	tx  *uow.UnitOfWork
	pub Publisher
}

// NewRelay tạo Relay đọc outbox bằng tx và gửi qua pub.
func NewRelay(tx *uow.UnitOfWork, pub Publisher) *Relay {
	return &Relay{tx: tx, pub: pub}
}

// Run gửi từng lô cho tới khi ctx hủy: nghỉ 1 giây giữa các lô, lô đủ 50 thì
// chạy tiếp ngay, lô lỗi thì nghỉ lùi dần tối đa 30 giây.
func (r *Relay) Run(ctx context.Context) {
	run(ctx, r.SendBatch)
}

func run(ctx context.Context, sendBatch func(context.Context) (int, error)) {
	failures := 0
	for ctx.Err() == nil {
		sent, err := sendBatch(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := idleWait
		switch {
		case err != nil:
			wait = backoff(failures, maxErrorWait)
			failures++
			slog.WarnContext(ctx, "outbox: gửi lô sự kiện lỗi", "sent", sent, "retry_in", wait.String(), "err", err)
		case sent == batchSize:
			failures = 0
			continue
		default:
			failures = 0
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// SendBatch gửi tối đa 50 sự kiện tới hạn theo thứ tự id và trả số sự kiện đã
// gửi. Mỗi sự kiện có transaction riêng, nên lỗi giữa lô không làm mất dấu các
// sự kiện trước. Sự kiện bị từ chối được lùi lần gửi và lô chạy tiếp; không nối
// được broker thì lô dừng với ErrUnavailable, sự kiện đó giữ nguyên.
func (r *Relay) SendBatch(ctx context.Context) (sent int, err error) {
	var last uuid.UUID
	for range batchSize {
		id, ok, err := r.sendNext(ctx, last)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return sent, err
		}
		if ok {
			sent++
		}
		last = id
	}
	return sent, nil
}

// sendNext gửi sự kiện tới hạn đầu tiên có id lớn hơn after và ghi kết quả;
// sent = false khi broker từ chối. Hết sự kiện thì trả pgx.ErrNoRows.
func (r *Relay) sendNext(ctx context.Context, after uuid.UUID) (id uuid.UUID, sent bool, err error) {
	var m Message
	var attempts int
	var rejected error
	err = r.tx.Do(ctx, func(ctx context.Context) error {
		tx := uow.Tx(ctx)
		if err := tx.QueryRow(ctx, claimNext, after).
			Scan(&m.ID, &m.Event, &m.Body, &m.Traceparent, &attempts); err != nil {
			return fmt.Errorf("outbox: đọc sự kiện chờ gửi: %w", err)
		}
		rejected = r.publish(ctx, m)
		switch {
		case rejected == nil:
			if _, err := tx.Exec(ctx, markSent, m.ID); err != nil {
				return fmt.Errorf("outbox: đánh dấu đã gửi %s: %w", m.ID, err)
			}
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(rejected, ErrUnavailable):
			return rejected
		default:
			if _, err := tx.Exec(ctx, postpone, m.ID, backoff(attempts, maxRetryDelay)); err != nil {
				return fmt.Errorf("outbox: lùi lần gửi %s: %w", m.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return uuid.UUID{}, false, err
	}

	log := slog.With("message_id", m.ID.String(), "event", m.Event,
		"trace_id", httpx.TraceID(httpx.WithTraceparent(ctx, m.Traceparent)))
	if rejected != nil {
		log.WarnContext(ctx, "outbox: broker từ chối sự kiện", "attempt_count", attempts+1, "err", rejected)
		return m.ID, false, nil
	}
	log.InfoContext(ctx, "sự kiện đã gửi")
	return m.ID, true, nil
}

// publish gửi m với hạn chờ riêng.
func (r *Relay) publish(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	return r.pub.Publish(ctx, m)
}

// backoff trả khoảng chờ 1s, 2s, 4s, ... sau failures lần lỗi trước đó, không quá limit.
func backoff(failures int, limit time.Duration) time.Duration {
	// Chặn số mũ để phép dịch không tràn; 2^9 giây đã vượt mọi limit.
	return min(time.Second<<min(failures, 9), limit)
}
