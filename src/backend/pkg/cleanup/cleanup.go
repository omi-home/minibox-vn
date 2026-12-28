// Package cleanup chạy các việc nền định kỳ cho tới khi context bị hủy.
package cleanup

import (
	"context"
	"log/slog"
	"time"
)

// Job là một việc nền: Run chạy tới khi xong hoặc context bị hủy.
type Job struct {
	// Name là tên job, ghi vào Error khi Run lỗi hoặc panic.
	Name string
	// Run thực hiện việc; lỗi được log Error và job sau vẫn chạy.
	Run func(ctx context.Context) error
}

// Run chạy mọi job ngay khi bắt đầu rồi mỗi every, cho tới khi ctx hủy.
// Job lỗi hoặc panic được log Error mang tên job và không chặn job còn lại.
func Run(ctx context.Context, every time.Duration, jobs ...Job) {
	if ctx.Err() != nil {
		return
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	runAll(ctx, jobs)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runAll(ctx, jobs)
		}
	}
}

// runAll chạy tuần tự mọi job; lỗi hoặc panic chỉ log Error với tên job.
func runAll(ctx context.Context, jobs []Job) {
	for _, job := range jobs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.ErrorContext(ctx, "cleanup: job panic", "job", job.Name, "panic", r)
				}
			}()
			if err := job.Run(ctx); err != nil {
				slog.ErrorContext(ctx, "cleanup: job lỗi", "job", job.Name, "err", err)
			}
		}()
	}
}
