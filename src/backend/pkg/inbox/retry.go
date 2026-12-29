package inbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"minibox/pkg/httpx"
)

// maxPingWait là khoảng chờ dài nhất giữa hai lần ping khi mất DB.
const maxPingWait = 30 * time.Second

// retryDelays là khoảng chờ sau từng lần lỗi; lỗi thêm một lần nữa thì chuyển
// sang dead-letter.
var retryDelays = [...]time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute}

// ErrDeadLetter báo message phải chuyển sang dead-letter; lỗi trả về bọc cả
// lỗi xử lý cuối cùng.
var ErrDeadLetter = errors.New("inbox: message phải chuyển sang dead-letter")

// retry gọi handle tới khi đạt, hết lượt thử hoặc ctx hủy. Lỗi trong lúc ping
// cũng lỗi là do mất DB: chờ DB trở lại rồi chạy lại, không tính là một lần lỗi.
func retry(ctx context.Context, m Message, handle Handler, ping func(context.Context) error) error {
	log := slog.With("message_id", m.ID.String(), "event", m.Event, "trace_id", httpx.TraceID(ctx))
	failures := 0
	for {
		err := protect(ctx, m, handle)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		malformed := errors.Is(err, ErrMalformed)
		if !malformed {
			pingErr := ping(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if pingErr != nil {
				log.WarnContext(ctx, "inbox: mất kết nối DB khi xử lý message, chờ DB trở lại",
					"attempt_count", failures, "err", err, "ping_err", pingErr)
				if err := waitForDatabase(ctx, ping); err != nil {
					return err
				}
				continue
			}
		}
		failures++
		log.WarnContext(ctx, "inbox: xử lý message lỗi", "attempt_count", failures, "err", err)
		if malformed || failures > len(retryDelays) {
			return fmt.Errorf("%w: %w", ErrDeadLetter, err)
		}
		if err := sleep(ctx, retryDelays[failures-1]); err != nil {
			return err
		}
	}
}

// protect chạy handle và đổi panic thành lỗi mang stack của nơi panic.
func protect(ctx context.Context, m Message, handle Handler) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("inbox: handler panic: %v\n%s", r, debug.Stack())
		}
	}()
	return handle(ctx, m)
}

// waitForDatabase chờ 1s, 2s, 4s, ... tối đa maxPingWait giữa các lần ping, tới
// khi ping đạt; ctx hủy thì trả ctx.Err().
func waitForDatabase(ctx context.Context, ping func(context.Context) error) error {
	for wait := time.Second; ; wait = min(2*wait, maxPingWait) {
		if err := sleep(ctx, wait); err != nil {
			return err
		}
		if ping(ctx) == nil {
			return nil
		}
	}
}

// sleep chờ hết d, hoặc trả ctx.Err() ngay khi ctx hủy.
func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
