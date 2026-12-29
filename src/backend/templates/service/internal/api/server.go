// Khi chép mẫu: thay các use case trong Deps và các handler ở cuối file bằng của service mới.

// Package api phục vụ HTTP của service mẫu: ánh xạ server sinh từ hợp đồng OpenAPI sang use case.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	middleware "github.com/oapi-codegen/nethttp-middleware"
	"github.com/oapi-codegen/runtime/types"

	"minibox/pkg/apperr"
	"minibox/pkg/authn"
	"minibox/pkg/httpx"
	"minibox/pkg/idempotency"
	"minibox/templates/service/internal/api/gen"
	"minibox/templates/service/internal/app/command"
	"minibox/templates/service/internal/app/query"
)

// maxBodyBytes là kích thước body tối đa của một request.
const maxBodyBytes = 8 << 10

// readyTimeout là thời gian tối đa chờ database trả lời ping.
const readyTimeout = 2 * time.Second

var (
	errInvalidRequest = apperr.New(apperr.Validation, "invalid_request", "Yêu cầu không hợp lệ.")
	errRouteNotFound  = apperr.New(apperr.NotFound, "not_found", "Không tìm thấy đường dẫn.")
)

// Deps là các thành phần NewHandler cần.
type Deps struct {
	// Verifier kiểm access token của mọi route.
	Verifier *authn.Verifier
	// CreateSampleItem là use case tạo mặt hàng mẫu.
	CreateSampleItem *command.CreateSampleItem
	// ListSampleItems là use case đọc danh sách mặt hàng mẫu.
	ListSampleItems *query.ListSampleItems
	// Idempotency giữ khóa chống trùng của các thao tác ghi.
	Idempotency *idempotency.Store
	// Ping kiểm database còn trả lời cho /health/ready; nil nghĩa là luôn sẵn sàng.
	Ping func(context.Context) error
}

// server cài gen.StrictServerInterface; lỗi trả nguyên cho httpx.WriteProblem.
type server struct{ deps Deps }

// NewHandler dựng http.Handler của service mẫu.
// Mọi request được kiểm theo hợp đồng OpenAPI nhúng trong gói gen trước khi tới handler.
// Hợp đồng nhúng hỏng là lỗi lập trình nên NewHandler panic.
func NewHandler(deps Deps) http.Handler {
	spec, err := gen.GetSpec()
	if err != nil {
		panic("sample api: đọc OpenAPI: " + err.Error())
	}
	// Phần tử sau bọc ngoài: guard kiểm quyền trước khi idempotent xét khóa.
	middlewares := []gen.StrictMiddlewareFunc{idempotent(deps.Idempotency), guard(deps.Verifier)}
	strict := gen.NewStrictHandlerWithOptions(&server{deps}, middlewares, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  badRequest,
		ResponseErrorHandlerFunc: writeError,
	})
	mux := http.NewServeMux()
	gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{BaseRouter: mux, ErrorHandlerFunc: badRequest})

	validate := middleware.OapiRequestValidatorWithOptions(spec, &middleware.Options{
		Options:               openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc}, // token do guard kiểm
		ErrorHandlerWithOpts:  invalidRequest,
		SilenceServersWarning: true,
	})

	root := http.NewServeMux()
	root.Handle("/health/", httpx.Health(func(ctx context.Context) error {
		if deps.Ping == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		return deps.Ping(ctx)
	}))
	root.Handle("/", noStore(httpx.LimitBody(maxBodyBytes)(validate(mux))))
	return httpx.RequestLog(httpx.Recover(root))
}

// noStore đặt Cache-Control: no-store cho mọi response, kể cả lỗi.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// badRequest ghi 400 invalid_request cho request mà mã sinh không đọc được; chi tiết lỗi không trả ra ngoài.
func badRequest(w http.ResponseWriter, r *http.Request, _ error) {
	httpx.WriteProblem(w, r, errInvalidRequest)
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
	if !errors.As(err, &ae) {
		slog.Error("sample api", "error", err, "trace_id", httpx.TraceID(r.Context()))
	}
	httpx.WriteProblem(w, r, err)
}

// CreateSampleItem tạo mặt hàng mẫu và trả id.
func (s *server) CreateSampleItem(ctx context.Context, req gen.CreateSampleItemRequestObject) (gen.CreateSampleItemResponseObject, error) {
	id, err := s.deps.CreateSampleItem.Handle(ctx, req.Body.Name)
	if err != nil {
		return nil, err
	}
	return gen.CreateSampleItem201JSONResponse{Id: types.UUID(id)}, nil
}

// ListSampleItems trả mọi mặt hàng mẫu theo tên.
func (s *server) ListSampleItems(ctx context.Context, _ gen.ListSampleItemsRequestObject) (gen.ListSampleItemsResponseObject, error) {
	items, err := s.deps.ListSampleItems.Handle(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gen.SampleItem, 0, len(items))
	for _, v := range items {
		out = append(out, gen.SampleItem{Id: types.UUID(v.ID), Name: v.Name, CreatedAt: v.CreatedAt})
	}
	return gen.ListSampleItems200JSONResponse{Items: out}, nil
}
