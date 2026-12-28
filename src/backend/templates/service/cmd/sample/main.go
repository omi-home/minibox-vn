// Khi chép mẫu: thay tên service, schema và biến môi trường bắt buộc bằng của service mới; giữ cấu trúc lệnh và thứ tự khởi động.

// Command sample chạy service mẫu: máy chủ HTTP, migration và nhận sự kiện identity.AccountRegistered.v1.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/config"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/pkg/inbox"
	"minibox/pkg/migrate"
	"minibox/pkg/rabbitmq"
	"minibox/pkg/uow"
	identcontracts "minibox/services/identity/contracts"
	"minibox/templates/service/contracts"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/api"
	"minibox/templates/service/internal/app/command"
	"minibox/templates/service/internal/app/query"
	"minibox/templates/service/internal/consumer"
	"minibox/templates/service/internal/store"
)

const schema = "sample"

// audience là aud của access token do identity phát cho service mẫu.
const audience = "minibox"

// listenAddr là địa chỉ server lắng nghe; biến để test chọn cổng trống.
var listenAddr = ":8080"

// healthURL là địa chỉ --healthcheck gọi; biến để test trỏ sang cổng khác.
var healthURL = "http://127.0.0.1:8080/health/ready"

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run chạy lệnh theo args và trả mã thoát. Kết quả của lệnh ghi ra stdout; lỗi ghi ra stderr.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	slog.SetDefault(slog.New(slog.NewJSONHandler(stderr, nil)))
	fl := flag.NewFlagSet("sample", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	doMigrate := fl.Bool("migrate", false, "áp migration rồi thoát")
	healthcheck := fl.Bool("healthcheck", false, "gọi /health/ready của chính service rồi thoát (0 khi sẵn sàng)")
	if err := fl.Parse(args); err != nil {
		return 2
	}

	var err error
	switch {
	case *healthcheck:
		err = httpx.CheckHealth(ctx, healthURL)
	case *doMigrate:
		err = runMigrate(ctx)
	default:
		err = runServer(ctx)
	}
	if err != nil {
		slog.Error("sample khởi động lỗi", "error", err)
		return 1
	}
	return 0
}

func runMigrate(ctx context.Context) error {
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		return err
	}
	// Truyền "--migrate" chuẩn hóa: flag cũng nhận -migrate và --migrate=true.
	handled, err := migrate.RunIfRequested(ctx, []string{"--migrate"}, schema, scripts)
	if err == nil && !handled {
		return errors.New("migration không được chạy")
	}
	return err
}

func runServer(ctx context.Context) error {
	if err := config.Require("DATABASE_URL", "RABBITMQ_URL", "JWT_ISSUER"); err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, config.Get("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("kết nối cơ sở dữ liệu: %w", err)
	}
	defer pool.Close()

	brokerURL := config.Get("RABBITMQ_URL")
	h := newHandler(pool, config.Get("JWT_ISSUER"))
	pub := rabbitmq.NewPublisher(brokerURL, contracts.SampleItemCreatedV1)
	defer func() { _ = pub.Close() }() // tiến trình sắp thoát, lỗi đóng không còn ý nghĩa
	tx := uow.New(pool)
	consume := func(ctx context.Context) {
		rabbitmq.Consume(ctx, brokerURL, rabbitmq.Queue{
			Name:   consumer.QueueName,
			Events: []string{identcontracts.AccountRegisteredV1},
		}, newProcessor(tx, pool).Process)
	}
	return serve(ctx, h, tx, pub, idempotency.New(tx), consume)
}

// serve chạy h cùng các việc nền. Khi ctx hủy, server xử lý xong request đang chạy
// rồi việc nền mới dừng; serve trả về khi cả hai đã dừng hẳn.
func serve(ctx context.Context, h http.Handler, tx *uow.UnitOfWork, pub publisher, keys *idempotency.Store, consume func(context.Context)) error {
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	wait := startBackground(background, tx, pub, keys, consume)
	defer wait()
	defer stop()
	return httpx.Serve(ctx, listenAddr, h)
}

// newHandler nối các use case với adapter trên pool thành http.Handler của service.
func newHandler(pool *pgxpool.Pool, issuer string) http.Handler {
	tx := uow.New(pool)
	return api.NewHandler(api.Deps{
		Verifier:         authn.NewVerifier(issuer, audience),
		CreateSampleItem: command.NewCreateSampleItem(tx, store.NewSampleItemRepo(pool), store.NewEventPublisher(), audit.Writer{}, systemClock{}),
		ListSampleItems:  query.NewListSampleItems(tx, store.NewSampleItemReader()),
		Idempotency:      idempotency.New(tx),
		Ping:             pool.Ping,
	})
}

// newProcessor nối handler nhận sự kiện identity.AccountRegistered.v1 với inbox của service mẫu.
func newProcessor(tx *uow.UnitOfWork, pool *pgxpool.Pool) *inbox.Processor {
	h := command.NewRememberAccount(store.NewKnownAccountRepo(pool), audit.Writer{})
	return inbox.NewProcessor(tx, pool.Ping, map[string]inbox.Handler{
		identcontracts.AccountRegisteredV1: consumer.AccountRegistered(h),
	})
}
