package httpx

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// shutdownTimeout là thời gian tối đa chờ request đang chạy khi dừng.
const shutdownTimeout = 30 * time.Second

// Serve chạy h trên addr đến khi ctx hủy, rồi chờ request đang chạy xử lý xong
// mới dừng. Trả nil khi dừng êm.
func Serve(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
