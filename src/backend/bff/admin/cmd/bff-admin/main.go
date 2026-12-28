// Command bff-admin chạy BFF của app admin: giữ phiên trong cookie mã hóa và chuyển tiếp tới identity.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"minibox/bff/admin/internal/api"
	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
	"minibox/pkg/config"
	"minibox/pkg/httpx"
)

const (
	listenAddr = ":8080"
	// identityTimeout giới hạn mỗi lần gọi identity.
	identityTimeout = 10 * time.Second
)

// healthURL là địa chỉ --healthcheck gọi; biến để test trỏ sang cổng khác.
var healthURL = "http://127.0.0.1:8080/health/ready"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run chạy máy chủ đến khi ctx hủy và trả mã thoát; lỗi ghi ra stderr.
func run(ctx context.Context, args []string, _, stderr io.Writer) int {
	slog.SetDefault(slog.New(slog.NewJSONHandler(stderr, nil)))
	fl := flag.NewFlagSet("bff-admin", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	healthcheck := fl.Bool("healthcheck", false, "gọi /health/ready của chính service rồi thoát (0 khi sẵn sàng)")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	var err error
	if *healthcheck {
		err = httpx.CheckHealth(ctx, healthURL)
	} else if h, herr := newHandler(); herr != nil {
		err = herr
	} else {
		err = httpx.Serve(ctx, listenAddr, h)
	}
	if err != nil {
		slog.Error("bff-admin khởi động lỗi", "error", err)
		return 1
	}
	return 0
}

// newHandler dựng handler từ IDENTITY_URL, ADMIN_ORIGIN và ADMIN_SESSION_KEY (32 byte, base64).
func newHandler() (http.Handler, error) {
	if err := config.Require("IDENTITY_URL", "ADMIN_ORIGIN", "ADMIN_SESSION_KEY"); err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(config.Get("ADMIN_SESSION_KEY"))
	if err != nil {
		return nil, errors.New("ADMIN_SESSION_KEY không phải base64")
	}
	codec, err := session.NewCodec(key)
	if err != nil {
		return nil, fmt.Errorf("ADMIN_SESSION_KEY: %w", err)
	}
	client, err := identity.NewClient(config.Get("IDENTITY_URL"),
		identity.WithHTTPClient(&http.Client{Timeout: identityTimeout}),
		identity.WithRequestEditorFn(api.ForwardTrace))
	if err != nil {
		return nil, fmt.Errorf("IDENTITY_URL: %w", err)
	}
	return api.NewHandler(api.Deps{
		Identity:  client,
		Sessions:  codec,
		Refresher: session.NewRefresher(client, time.Now),
		Origin:    config.Get("ADMIN_ORIGIN"),
	}), nil
}
