package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"minibox/pkg/cleanup"
	"minibox/pkg/idempotency"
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

// startBackground chạy relay, khai exchange và dọn dữ liệu quá hạn cho tới khi
// ctx hủy. wait chờ mọi việc nền dừng hẳn; chỉ đóng pool và pub sau đó.
func startBackground(ctx context.Context, tx *uow.UnitOfWork, pub publisher, keys *idempotency.Store) (wait func()) {
	var wg sync.WaitGroup
	wg.Go(func() { declareEvents(ctx, pub) })
	wg.Go(func() { outbox.NewRelay(tx, pub).Run(ctx) })
	wg.Go(func() {
		cleanup.Run(ctx, purgeInterval,
			cleanup.Job{Name: "idempotency_key", Run: keys.Purge},
			cleanup.Job{Name: "outbox", Run: func(ctx context.Context) error { return outbox.Purge(ctx, tx) }},
		)
	})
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
