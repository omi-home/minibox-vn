// Package api phục vụ HTTP của identity: ánh xạ server sinh từ hợp đồng OpenAPI sang use case.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	middleware "github.com/oapi-codegen/nethttp-middleware"

	"minibox/pkg/apperr"
	"minibox/pkg/authn"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/app/query"
)

// maxBodyBytes là kích thước body tối đa của một request.
const maxBodyBytes = 8 << 10

// readyTimeout là thời gian tối đa chờ database trả lời ping.
const readyTimeout = 2 * time.Second

var (
	errInvalidRequest = apperr.New(apperr.Validation, "invalid_request", "Yêu cầu không hợp lệ.")
	errRouteNotFound  = apperr.New(apperr.NotFound, "not_found", "Không tìm thấy đường dẫn.")
)

// KeySet cung cấp JWKS công khai để service khác kiểm access token.
type KeySet interface {
	// JWKS trả JWKS dạng JSON của các khóa còn dùng được.
	JWKS() ([]byte, error)
}

// Deps là các thành phần NewHandler cần.
type Deps struct {
	// Verifier kiểm access token của các route cần đăng nhập.
	Verifier *authn.Verifier
	// Keys cung cấp JWKS cho /.well-known/jwks.json.
	Keys KeySet
	// Activate là use case kích hoạt tài khoản.
	Activate *command.Activate
	// Login là use case đăng nhập.
	Login *command.Login
	// Refresh là use case làm mới phiên.
	Refresh *command.Refresh
	// Logout là use case đăng xuất.
	Logout *command.Logout
	// Me là use case đọc hồ sơ người dùng hiện tại.
	Me *query.Me
	// EnrollMFA là use case bắt đầu đăng ký MFA.
	EnrollMFA *command.EnrollMFA
	// ConfirmMFA là use case xác nhận đăng ký MFA.
	ConfirmMFA *command.ConfirmMFA
	// VerifyMFA là use case xác minh MFA khi đăng nhập hoặc xác thực lại.
	VerifyMFA *command.VerifyMFA
	// ChangePassword là use case đổi mật khẩu của chính người dùng.
	ChangePassword *command.ChangePassword
	// Staff là use case đọc nhân viên.
	Staff *query.Staff
	// CreateStaff là use case tạo nhân viên mới.
	CreateStaff *command.CreateStaff
	// ChangeAssignments là use case đổi phân công vai trò của nhân viên.
	ChangeAssignments *command.ChangeAssignments
	// LockStaff là use case khóa và mở khóa nhân viên.
	LockStaff *command.LockStaff
	// ResetStaff là use case cấp lại link kích hoạt cho nhân viên.
	ResetStaff *command.ResetStaff
	// Roles là use case đọc vai trò và người giữ vai trò.
	Roles *query.Roles
	// ChangeRole là use case sửa tập quyền của một vai trò.
	ChangeRole *command.ChangeRole
	// Audit là use case đọc nhật ký đã lọc và phân trang.
	Audit *query.Audit
	// Idempotency giữ khóa chống trùng của các thao tác ghi về nhân viên và vai trò.
	Idempotency *idempotency.Store
	// Ping kiểm database còn trả lời cho /health/ready; nil nghĩa là luôn sẵn sàng.
	Ping func(context.Context) error
}

// server cài gen.StrictServerInterface; lỗi trả nguyên cho httpx.WriteProblem.
type server struct{ deps Deps }

// NewHandler dựng http.Handler của identity, gồm cả /.well-known/jwks.json.
// Mọi request được kiểm theo hợp đồng OpenAPI nhúng trong gói gen trước khi tới handler.
// Hợp đồng nhúng hỏng là lỗi lập trình nên NewHandler panic.
func NewHandler(deps Deps) http.Handler {
	spec, err := gen.GetSpec()
	if err != nil {
		panic("identity api: đọc OpenAPI: " + err.Error())
	}
	s := &server{deps}
	// Phần tử sau bọc ngoài: guard kiểm quyền trước khi idempotent xét khóa.
	middlewares := []gen.StrictMiddlewareFunc{idempotent(deps.Idempotency), guard(deps.Verifier, time.Now)}
	strict := gen.NewStrictHandlerWithOptions(s, middlewares, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  func(w http.ResponseWriter, r *http.Request, _ error) { httpx.WriteProblem(w, r, errInvalidRequest) },
		ResponseErrorHandlerFunc: writeError,
	})
	mux := http.NewServeMux()
	gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) { httpx.WriteProblem(w, r, errInvalidRequest) },
	})

	validate := middleware.OapiRequestValidatorWithOptions(spec, &middleware.Options{
		Options:               openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc}, // token do guard kiểm
		ErrorHandlerWithOpts:  invalidRequest,
		SilenceServersWarning: true,
	})
	api := httpx.LimitBody(maxBodyBytes)(validate(mux))

	root := http.NewServeMux()
	root.HandleFunc("GET /.well-known/jwks.json", s.jwks)
	root.Handle("/health/", httpx.Health(func(ctx context.Context) error {
		if deps.Ping == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		return deps.Ping(ctx)
	}))
	root.Handle("/", noStore(api))
	return httpx.RequestLog(httpx.Recover(root))
}

// noStore đặt Cache-Control: no-store cho mọi response, kể cả lỗi.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// invalidRequest đổi lỗi của bộ kiểm request thành problem: 404 khi không có route,
// 413 khi body vượt giới hạn, còn lại 400 invalid_request. Chi tiết lỗi không trả ra ngoài.
func invalidRequest(_ context.Context, err error, w http.ResponseWriter, r *http.Request, opts middleware.ErrorHandlerOpts) {
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		httpx.WriteProblem(w, r, mbe)
	case opts.MatchedRoute == nil:
		httpx.WriteProblem(w, r, errRouteNotFound)
	default:
		httpx.WriteProblem(w, r, errInvalidRequest)
	}
}

// writeError ghi lỗi của handler; lỗi ngoài apperr được log (không kèm dữ liệu request) và thành 500.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperr.Error
	var mbe *http.MaxBytesError
	if !errors.As(err, &ae) && !errors.As(err, &mbe) {
		slog.Error("identity api", "error", err, "trace_id", httpx.TraceID(r.Context()))
	}
	httpx.WriteProblem(w, r, err)
}

// jwks trả JWKS công khai; đây là response duy nhất được cache.
func (s *server) jwks(w http.ResponseWriter, r *http.Request) {
	b, err := s.deps.Keys.JWKS()
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(b)
}

func tokenPair(t app.Tokens) gen.TokenPair {
	return gen.TokenPair{
		AccessToken:          t.AccessToken,
		AccessTokenExpiresAt: t.AccessTokenExpiresAt,
		RefreshToken:         t.RefreshToken,
		SessionExpiresAt:     t.SessionExpiresAt,
	}
}

// Activate đặt mật khẩu bằng link kích hoạt.
func (s *server) Activate(ctx context.Context, req gen.ActivateRequestObject) (gen.ActivateResponseObject, error) {
	err := s.deps.Activate.Handle(ctx, command.ActivateInput{Token: req.Body.Token, Password: req.Body.Password})
	if err != nil {
		return nil, err
	}
	return gen.Activate204Response{}, nil
}

// Login đăng nhập bằng email và mật khẩu.
func (s *server) Login(ctx context.Context, req gen.LoginRequestObject) (gen.LoginResponseObject, error) {
	t, err := s.deps.Login.Handle(ctx, command.LoginInput{Identifier: req.Body.Identifier, Password: req.Body.Password, Address: clientAddress(req.Params.XClientAddress)})
	if err != nil {
		return nil, err
	}
	return gen.Login200JSONResponse(tokenPair(t)), nil
}

// clientAddress chuẩn hóa header X-Client-Address thành khóa đếm theo địa
// chỉ: bỏ dạng IPv4-mapped và zone, IPv4 giữ cả địa chỉ, IPv6 chỉ giữ tiền
// tố /64 đã mask. Header thiếu hoặc không phải IP hợp lệ đều thành rỗng, và
// đăng nhập bỏ qua giới hạn theo IP.
func clientAddress(raw *string) string {
	if raw == nil {
		return ""
	}
	addr, err := netip.ParseAddr(*raw)
	if err != nil {
		return ""
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

// Refresh đổi refresh token lấy cặp token mới.
func (s *server) Refresh(ctx context.Context, req gen.RefreshRequestObject) (gen.RefreshResponseObject, error) {
	t, err := s.deps.Refresh.Handle(ctx, req.Body.RefreshToken)
	if err != nil {
		return nil, err
	}
	return gen.Refresh200JSONResponse(tokenPair(t)), nil
}

// Logout hủy phiên; token lạ hay đã hết hiệu lực vẫn trả 204.
func (s *server) Logout(ctx context.Context, req gen.LogoutRequestObject) (gen.LogoutResponseObject, error) {
	if err := s.deps.Logout.Handle(ctx, req.Body.RefreshToken); err != nil {
		return nil, err
	}
	return gen.Logout204Response{}, nil
}
