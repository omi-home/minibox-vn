// Command identity chạy service identity: máy chủ HTTP, migration và tạo chủ shop.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/audit"
	"minibox/pkg/authn"
	"minibox/pkg/config"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/pkg/migrate"
	"minibox/pkg/rabbitmq"
	"minibox/pkg/uow"
	"minibox/services/identity/contracts"
	"minibox/services/identity/database"
	"minibox/services/identity/internal/api"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/store"
)

const schema = "identity"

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
	fl := flag.NewFlagSet("identity", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	doMigrate := fl.Bool("migrate", false, "áp migration rồi thoát")
	createOwner := fl.Bool("create-owner", false, "tạo chủ shop và in link kích hoạt")
	email := fl.String("email", "", "email của chủ shop (dùng với --create-owner)")
	name := fl.String("name", "", "tên hiển thị của chủ shop (mặc định: phần trước @ của email)")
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
	case *createOwner:
		err = runCreateOwner(ctx, *email, *name, stdout)
	default:
		err = runServer(ctx)
	}
	if err != nil {
		slog.Error("identity khởi động lỗi", "error", err)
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

func runCreateOwner(ctx context.Context, email, displayName string, stdout io.Writer) error {
	if err := config.Require("DATABASE_URL", "ADMIN_ORIGIN"); err != nil {
		return err
	}
	if email == "" {
		return errors.New("thiếu --email")
	}
	if displayName == "" {
		displayName, _, _ = strings.Cut(strings.TrimSpace(email), "@")
	}
	pool, err := pgxpool.New(ctx, config.Get("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("kết nối cơ sở dữ liệu: %w", err)
	}
	defer pool.Close()

	out, err := command.NewCreateOwner(uow.New(pool), store.NewAccountRepo(pool), store.NewAssignmentRepo(), store.NewEventPublisher(), systemClock{}).
		Handle(ctx, command.CreateOwnerInput{Email: email, DisplayName: displayName})
	if err != nil {
		return fmt.Errorf("tạo chủ shop: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "%s/activate#token=%s\n", strings.TrimRight(config.Get("ADMIN_ORIGIN"), "/"), out.ActivationToken)
	return err
}

func runServer(ctx context.Context) error {
	if err := config.Require("DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY", "MFA_ENCRYPTION_KEY", "RABBITMQ_URL"); err != nil {
		return err
	}
	mfaKey, err := base64.StdEncoding.DecodeString(config.Get("MFA_ENCRYPTION_KEY"))
	if err != nil {
		return errors.New("MFA_ENCRYPTION_KEY không phải base64")
	}
	cipher, err := store.NewSecretCipher(mfaKey)
	if err != nil {
		return fmt.Errorf("MFA_ENCRYPTION_KEY: %w", err)
	}
	issuer := config.Get("JWT_ISSUER")
	signer, err := store.NewSigner(issuer, unescapeNewlines(config.Get("JWT_SIGNING_KEY")),
		unescapeNewlines(config.Get("JWT_PREVIOUS_PUBLIC_KEYS")))
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, config.Get("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("kết nối cơ sở dữ liệu: %w", err)
	}
	defer pool.Close()

	h, err := newHandler(ctx, pool, issuer, signer, cipher)
	if err != nil {
		return err
	}
	pub := rabbitmq.NewPublisher(config.Get("RABBITMQ_URL"), contracts.AccountRegisteredV1)
	defer func() { _ = pub.Close() }() // tiến trình sắp thoát, lỗi đóng không còn ý nghĩa
	tx := uow.New(pool)
	return serve(ctx, h, tx, pub, idempotency.New(tx))
}

// serve chạy h cùng các việc nền. Khi ctx hủy, server xử lý xong request đang chạy
// rồi việc nền mới dừng; serve trả về khi cả hai đã dừng hẳn.
func serve(ctx context.Context, h http.Handler, tx *uow.UnitOfWork, pub publisher, keys *idempotency.Store) error {
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	wait := startBackground(background, tx, pub, keys)
	defer wait()
	defer stop()
	return httpx.Serve(ctx, listenAddr, h)
}

// newHandler nối các use case với adapter trên pool thành http.Handler của service.
func newHandler(ctx context.Context, pool *pgxpool.Pool, issuer string, signer *store.Signer, cipher *store.SecretCipher) (http.Handler, error) {
	tx := uow.New(pool)
	accounts, sessions, hasher, clock := store.NewAccountRepo(pool), store.NewSessionRepo(pool), store.NewArgon2Hasher(), systemClock{}
	assignments := store.NewAssignmentRepo()
	limiter := store.NewAttemptRepo()
	mfa := store.NewMFARepo(cipher)
	login, err := command.NewLogin(ctx, tx, accounts, sessions, hasher, signer, clock, assignments, limiter, audit.Writer{})
	if err != nil {
		return nil, err
	}
	return api.NewHandler(api.Deps{
		Verifier:  authn.NewVerifierWithKeys(issuer, store.Audience, signer),
		Keys:      signer,
		Activate:  command.NewActivate(tx, accounts, hasher, clock),
		Login:     login,
		Refresh:   command.NewRefresh(tx, accounts, sessions, signer, clock, assignments),
		Logout:    command.NewLogout(tx, sessions, clock),
		Me:        query.NewMe(tx, accounts, mfa, assignments),
		EnrollMFA: command.NewEnrollMFA(tx, accounts, mfa, clock),
		ConfirmMFA: command.NewConfirmMFA(tx, accounts, sessions, mfa, assignments, limiter,
			audit.Writer{}, signer, clock),
		VerifyMFA: command.NewVerifyMFA(tx, accounts, sessions, mfa, assignments, limiter,
			audit.Writer{}, signer, clock),
		ChangePassword: command.NewChangePassword(tx, accounts, sessions, hasher, limiter,
			audit.Writer{}, clock),
		Staff:             query.NewStaff(tx, store.NewStaffReader()),
		CreateStaff:       command.NewCreateStaff(tx, accounts, store.NewRoleRepo(), assignments, store.NewEventPublisher(), audit.Writer{}, clock),
		ChangeAssignments: command.NewChangeAssignments(tx, accounts, store.NewRoleRepo(), assignments, audit.Writer{}, clock),
		LockStaff:         command.NewLockStaff(tx, accounts, sessions, assignments, audit.Writer{}, clock),
		ResetStaff:        command.NewResetStaff(tx, accounts, sessions, mfa, assignments, audit.Writer{}, clock),
		Roles:             query.NewRoles(tx, store.NewRoleReader()),
		ChangeRole:        command.NewChangeRole(tx, store.NewRoleRepo(), audit.Writer{}, clock),
		Audit:             query.NewAudit(tx, store.NewAuditReader()),
		Idempotency:       idempotency.New(tx),
		Ping:              pool.Ping,
	}), nil
}

// unescapeNewlines đổi chuỗi `\n` thành xuống dòng để đặt khóa PEM trong biến môi trường một dòng.
func unescapeNewlines(s string) []byte { return []byte(strings.ReplaceAll(s, `\n`, "\n")) }
