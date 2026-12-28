// Khi chép mẫu: thay publisher và danh sách việc dọn bằng của service mới; giữ cấu trúc khai exchange có thử lại và dừng theo ctx.

package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"minibox/pkg/cleanup"
	"minibox/pkg/idempotency"
	"minibox/pkg/inbox"
	"minibox/pkg/outbox"
	"minibox/pkg/uow"
)

const (
	purgeInterval  = time.Hour
	declareTimeout = 5 * time.Second
	maxDeclareWait = 30 * time.Second // giữa hai lần khai exchange khi lỗi
)

// publisher gửi sự kiện của outbox và khai exchange cho chúng.
type publisher interface {
	outbox.Publisher
	Declare(ctx context.Context) error
}

// startBackground chạy relay, khai exchange, dọn dữ liệu quá hạn và consumer cho
// tới khi ctx hủy. consume nil nghĩa là không chạy consumer. wait chờ mọi việc
// nền dừng hẳn; chỉ đóng pool và pub sau đó.
func startBackground(ctx context.Context, tx *uow.UnitOfWork, pub publisher, keys *idempotency.Store, consume func(context.Context)) (wait func()) {
	var wg sync.WaitGroup
	wg.Go(func() { declareEvents(ctx, pub) })
	wg.Go(func() { outbox.NewRelay(tx, pub).Run(ctx) })
	wg.Go(func() {
		cleanup.Run(ctx, purgeInterval,
			cleanup.Job{Name: "idempotency_key", Run: keys.Purge},
			cleanup.Job{Name: "outbox", Run: func(ctx context.Context) error { return outbox.Purge(ctx, tx) }},
			cleanup.Job{Name: "inbox", Run: func(ctx context.Context) error { return inbox.Purge(ctx, tx) }},
		)
	})
	if consume != nil {
		wg.Go(func() { consume(ctx) })
	}
	return wg.Wait
}

// declareEvents khai exchange tới khi thành công hoặc ctx hủy, nghỉ lùi dần từ 1
// giây giữa các lần lỗi.
func declareEvents(ctx context.Context, pub publisher) {
	for wait := time.Second; ; wait = min(2*wait, maxDeclareWait) {
		err := declareOnce(ctx, pub)
		if err == nil || ctx.Err() != nil {
			return
		}
		slog.WarnContext(ctx, "khai exchange lỗi", "retry_in", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// declareOnce có hạn chờ riêng: broker im lặng giữa chừng sẽ giữ kết nối mà relay
// dùng chung.
func declareOnce(ctx context.Context, pub publisher) error {
	ctx, cancel := context.WithTimeout(ctx, declareTimeout)
	defer cancel()
	return pub.Declare(ctx)
}
