package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
	"minibox/pkg/apperr"
	"minibox/pkg/httpx"
)

// maxForwardBody là kích thước tối đa đọc từ một response thành công của identity khi chuyển tiếp.
const maxForwardBody = 1 << 20

var errSessionExpired = apperr.New(apperr.Unauthorized, "session_expired", "Phiên đăng nhập đã hết hạn.")

// authState phân biệt kết quả kiểm phiên để mỗi nơi gọi tự quyết cách trả lỗi:
// authorized trả 401 session_expired còn GetSession trả anonymous.
type authState int

const (
	// authOK là phiên hợp lệ, kèm Data đã làm mới khi cần.
	authOK authState = iota
	// authMissing là không có hay hỏng cookie phiên.
	authMissing
	// authExpired là phiên từng hợp lệ nhưng hết hạn hay bị identity từ chối làm mới; cookie đã bị xóa.
	authExpired
	// authUnavailable là identity không làm mới được phiên; err kèm theo, cookie giữ nguyên.
	authUnavailable
	// authCookieError là ghi cookie phiên mới lỗi; err kèm theo.
	authCookieError
)

// resolveSession kiểm phiên trong cookie của r mà không ghi thân lỗi nào: hết hạn thì xóa cookie,
// token sắp hết hạn thì làm mới và ghi cookie mới ngay kể cả khi bước sau lỗi.
func (s *server) resolveSession(w http.ResponseWriter, r *http.Request) (session.Data, authState, error) {
	d, ok := s.deps.Sessions.Read(r)
	if !ok {
		return session.Data{}, authMissing, nil
	}
	if !d.SessionExpiresAt.After(time.Now()) {
		s.deps.Sessions.Clear(w)
		return session.Data{}, authExpired, nil
	}
	fresh, changed, err := s.deps.Refresher.Ensure(r.Context(), d)
	switch {
	case errors.Is(err, session.ErrExpired):
		s.deps.Sessions.Clear(w)
		return session.Data{}, authExpired, nil
	case err != nil:
		return session.Data{}, authUnavailable, err
	}
	if changed {
		if err := s.deps.Sessions.Write(w, fresh); err != nil {
			return session.Data{}, authCookieError, err
		}
	}
	return fresh, authOK, nil
}

// authorized kiểm phiên của r, ghi 401 session_expired khi thiếu hoặc hết hạn phiên
// (403, 404, 409 của identity không đi qua đây) và 503 khi identity không liên lạc được.
// Trả false kèm response đã ghi xong thì caller dừng ngay; cookie mới đã ghi vẫn đứng.
func (s *server) authorized(w http.ResponseWriter, r *http.Request) (session.Data, bool) {
	d, state, err := s.resolveSession(w, r)
	switch state {
	case authOK:
		return d, true
	case authMissing, authExpired:
		httpx.WriteProblem(w, r, errSessionExpired)
	case authUnavailable:
		unavailable(w, r, err)
	case authCookieError:
		slog.Error("ghi cookie phiên", "error", err, "trace_id", httpx.TraceID(r.Context()))
		httpx.WriteProblem(w, r, err)
	}
	return session.Data{}, false
}

// forward gọi identity thay người dùng đã qua authorized: bearer mang access token của phiên.
// Lỗi 4xx được chuyển tiếp nguyên trạng (kèm Retry-After khi có) trừ 401 khác step_up_required thì
// xóa cookie; 5xx và lỗi liên lạc thành 503 giữ nguyên cookie. Response thành công (2xx) đọc tối đa
// 1 MiB rồi giao cho write; body quá giới hạn hay write lỗi thì thành 503.
func (s *server) forward(w http.ResponseWriter, r *http.Request,
	call func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error),
	write func(*http.Response) error) {
	d, ok := s.authorized(w, r)
	if !ok {
		return
	}
	bearer := func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+d.AccessToken)
		return nil
	}
	resp, err := call(r.Context(), bearer)
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		var p identity.Problem
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxIdentityBody+1))
		if rerr != nil || len(body) > maxIdentityBody || json.Unmarshal(body, &p) != nil || p.Code == "" {
			unavailable(w, r, errors.New("identity trả "+resp.Status))
			return
		}
		if resp.StatusCode == http.StatusUnauthorized && p.Code != "step_up_required" {
			// Phiên không còn hợp lệ với identity: bỏ cookie đã ghi trong request này rồi xóa.
			w.Header().Del("Set-Cookie")
			s.deps.Sessions.Clear(w)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			w.Header().Set("Retry-After", ra)
		}
		p.Status, p.Type, p.Title = resp.StatusCode, "urn:minibox:error:"+p.Code, http.StatusText(resp.StatusCode)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(resp.StatusCode)
		_ = json.NewEncoder(w).Encode(p)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		unavailable(w, r, errors.New("identity trả "+resp.Status))
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardBody+1))
	if err != nil || len(body) > maxForwardBody {
		unavailable(w, r, errors.New("identity trả body vượt giới hạn"))
		return
	}
	resp.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := write(resp); err != nil {
		unavailable(w, r, err)
		return
	}
}
