// Package api phục vụ HTTP của bff-admin: giữ phiên trong cookie mã hóa và chuyển tiếp tới identity.
// Không response nào chứa token.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	middleware "github.com/oapi-codegen/nethttp-middleware"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
	"minibox/pkg/apperr"
	"minibox/pkg/httpx"
)

const (
	// maxBodyBytes là kích thước body tối đa của một request.
	maxBodyBytes = 8 << 10
	// maxIdentityBody là kích thước tối đa đọc từ một response của identity.
	maxIdentityBody = 64 << 10
)

// meTimeout giới hạn lần gọi GET /me khi đọc phiên; biến để test rút ngắn.
var meTimeout = 2 * time.Second

var (
	errInvalidRequest = apperr.New(apperr.Validation, "invalid_request", "Yêu cầu không hợp lệ.")
	errRouteNotFound  = apperr.New(apperr.NotFound, "not_found", "Không tìm thấy đường dẫn.")
	errUnavailable    = apperr.New(apperr.Unavailable, "service_unavailable", "Dịch vụ tạm thời không khả dụng, hãy thử lại sau.")
)

// Deps là các thành phần NewHandler cần.
type Deps struct {
	// Identity là client gọi service identity.
	Identity identity.ClientInterface
	// Sessions đọc và ghi cookie phiên.
	Sessions *session.Codec
	// Refresher làm mới access token sắp hết hạn.
	Refresher *session.Refresher
	// Origin là origin của app admin, ví dụ https://admin.minibox.vn; request ghi phải mang đúng Origin này.
	Origin string
}

// server cài gen.ServerInterface; cần ResponseWriter để đặt và xóa cookie.
type server struct{ deps Deps }

// NewHandler dựng http.Handler của bff-admin. Request ghi phải có đúng Origin, rồi được kiểm
// theo hợp đồng OpenAPI nhúng trong gói gen trước khi tới handler. Mọi response có Cache-Control: no-store.
// Hợp đồng nhúng hỏng là lỗi lập trình nên NewHandler panic.
func NewHandler(deps Deps) http.Handler {
	spec, err := gen.GetSpec()
	if err != nil {
		panic("bff-admin api: đọc OpenAPI: " + err.Error())
	}
	mux := http.NewServeMux()
	gen.HandlerWithOptions(&server{deps}, gen.StdHTTPServerOptions{
		BaseRouter:       mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) { httpx.WriteProblem(w, r, errInvalidRequest) },
	})
	validate := middleware.OapiRequestValidatorWithOptions(spec, &middleware.Options{
		Options:               openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
		ErrorHandlerWithOpts:  invalidRequest,
		SilenceServersWarning: true,
	})
	h := requireOrigin(deps.Origin)(httpx.LimitBody(maxBodyBytes)(validate(mux)))

	// Health đứng ngoài kiểm Origin, hợp đồng và phiên; ready không phụ thuộc identity.
	root := http.NewServeMux()
	root.Handle("/health/", httpx.Health(nil))
	root.Handle("/", noStore(h))
	return httpx.RequestLog(httpx.Recover(root))
}

// ForwardTrace là identity.RequestEditorFn đặt traceparent cho request tới identity,
// mang trace_id của request đang xử lý để log hai bên nối được với nhau.
func ForwardTrace(ctx context.Context, req *http.Request) error {
	id := httpx.TraceID(ctx)
	if id == "" {
		return nil
	}
	span := make([]byte, 8)
	_, _ = rand.Read(span)
	req.Header.Set("traceparent", "00-"+id+"-"+hex.EncodeToString(span)+"-01")
	return nil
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

// unavailable log nguyên nhân (không kèm dữ liệu request) và trả 503 service_unavailable.
func unavailable(w http.ResponseWriter, r *http.Request, err error) {
	slog.Warn("identity không sẵn sàng", "error", err, "path", r.URL.Path, "trace_id", httpx.TraceID(r.Context()))
	httpx.WriteProblem(w, r, errUnavailable)
}

// decodeBody đọc body JSON đã được kiểm theo hợp đồng vào v.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		httpx.WriteProblem(w, r, errInvalidRequest)
		return false
	}
	return true
}

// relay trả response lỗi 4xx của identity cho trình duyệt với đúng status và mã lỗi;
// response khác (5xx, không phải problem) thành 503. Trả false khi resp là 2xx và chưa ghi gì.
func relay(w http.ResponseWriter, r *http.Request, resp *http.Response) bool {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return false
	}
	p, ok := decodeProblem(resp)
	if !ok {
		unavailable(w, r, errors.New("identity trả "+resp.Status))
		return true
	}
	writeProblem(w, resp, p)
	return true
}

// drain đọc bỏ phần còn lại của body rồi đóng để kết nối được dùng lại.
func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxIdentityBody))
	_ = resp.Body.Close()
}

// Activate đặt mật khẩu bằng link kích hoạt; không đụng tới cookie phiên.
func (s *server) Activate(w http.ResponseWriter, r *http.Request) {
	var body gen.ActivateRequest
	if !decodeBody(w, r, &body) {
		return
	}
	resp, err := s.deps.Identity.Activate(r.Context(), identity.ActivateJSONRequestBody{Token: body.Token, Password: body.Password})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if relay(w, r, resp) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Login đăng nhập qua identity và giữ cặp token trong cookie phiên; response không chứa token.
func (s *server) Login(w http.ResponseWriter, r *http.Request) {
	var body gen.LoginRequest
	if !decodeBody(w, r, &body) {
		return
	}
	resp, err := s.deps.Identity.Login(r.Context(), nil, identity.LoginJSONRequestBody{Identifier: body.Identifier, Password: body.Password})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if relay(w, r, resp) {
		return
	}
	var p identity.TokenPair
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIdentityBody)).Decode(&p); err != nil {
		unavailable(w, r, err)
		return
	}
	err = s.deps.Sessions.Write(w, session.Data{
		AccessToken:          p.AccessToken,
		AccessTokenExpiresAt: p.AccessTokenExpiresAt,
		RefreshToken:         p.RefreshToken,
		SessionExpiresAt:     p.SessionExpiresAt,
	})
	if err != nil {
		slog.Error("ghi cookie phiên", "error", err, "trace_id", httpx.TraceID(r.Context()))
		httpx.WriteProblem(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Logout báo identity hủy phiên rồi luôn xóa cookie và trả 204, kể cả khi identity lỗi.
func (s *server) Logout(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.deps.Sessions.Read(r); ok {
		resp, err := s.deps.Identity.Logout(r.Context(), identity.LogoutJSONRequestBody{RefreshToken: d.RefreshToken})
		switch {
		case err != nil:
			slog.Warn("identity không hủy được phiên", "error", err, "trace_id", httpx.TraceID(r.Context()))
		default:
			if resp.StatusCode != http.StatusNoContent {
				slog.Warn("identity không hủy được phiên", "status", resp.StatusCode, "trace_id", httpx.TraceID(r.Context()))
			}
			drain(resp)
		}
	}
	s.deps.Sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

// GetSession trả trạng thái phiên suy từ GET /me: làm mới access token khi cần, phiên hết hạn
// thì xóa cookie và trả anonymous. Phiên chưa qua MFA trả mfa_required khi đã bật MFA hoặc
// mfa_setup_required khi chưa bật, không kèm user; đã qua MFA trả signed_in kèm quyền và vai
// trò. Cặp token vừa xoay luôn được ghi vào cookie ngay sau khi làm mới, kể cả khi bước sau
// lỗi; identity lỗi thì trả 503 và không bao giờ xóa phiên.
// GET /session trả anonymous thay vì 401 để app admin tự chuyển trang đăng nhập.
func (s *server) GetSession(w http.ResponseWriter, r *http.Request) {
	d, err := s.resolveSession(w, r)
	if errors.Is(err, errSessionExpired) {
		writeSession(w, gen.Session{State: gen.Anonymous})
		return
	}
	if err != nil {
		writeAuthError(w, r, err)
		return
	}

	// Giới hạn riêng cho GET /me: app admin chỉ chờ 3 giây.
	ctx, cancel := context.WithTimeout(r.Context(), meTimeout)
	defer cancel()
	resp, err := s.deps.Identity.GetMe(ctx, func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+d.AccessToken)
		return nil
	})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		s.anonymous(w)
		return
	case resp.StatusCode != http.StatusOK:
		unavailable(w, r, errors.New("identity trả "+resp.Status))
		return
	}
	var me identity.Me
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIdentityBody)).Decode(&me); err != nil {
		unavailable(w, r, err)
		return
	}
	// Suy trạng thái phiên từ cờ MFA của /me: chưa qua MFA thì không kèm user,
	// đã bật MFA là mfa_required, chưa bật là mfa_setup_required.
	if !me.MfaVerified {
		if me.MfaEnabled {
			writeSession(w, gen.Session{State: gen.MfaRequired})
		} else {
			writeSession(w, gen.Session{State: gen.MfaSetupRequired})
		}
		return
	}
	perms := me.Permissions
	if perms == nil {
		perms = []string{}
	}
	roles := make([]gen.UserRole, 0, len(me.Roles))
	for _, role := range me.Roles {
		farms := role.Farms
		if farms == nil {
			farms = []string{}
		}
		warehouses := role.Warehouses
		if warehouses == nil {
			warehouses = []string{}
		}
		roles = append(roles, gen.UserRole{Code: role.Code, Name: role.Name, Farms: farms, Warehouses: warehouses})
	}
	writeSession(w, gen.Session{State: gen.SignedIn, User: &gen.User{
		Id:          me.Id,
		Email:       me.Email,
		DisplayName: me.DisplayName,
		Kind:        gen.UserKind(me.Kind),
		MfaEnabled:  me.MfaEnabled,
		Permissions: perms,
		Roles:       roles,
	}})
}

// anonymous xóa cookie phiên rồi trả state anonymous; cookie vừa ghi trong request này bị bỏ.
func (s *server) anonymous(w http.ResponseWriter) {
	w.Header().Del("Set-Cookie")
	s.deps.Sessions.Clear(w)
	writeSession(w, gen.Session{State: gen.Anonymous})
}

func writeSession(w http.ResponseWriter, v gen.Session) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}
