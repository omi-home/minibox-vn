package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
	"minibox/pkg/apperr"
	"minibox/pkg/httpx"
)

// maxForwardBody là kích thước tối đa đọc từ một response thành công của identity khi chuyển tiếp.
const maxForwardBody = 1 << 20

var errSessionExpired = apperr.New(apperr.Unauthorized, "session_expired", "Phiên đăng nhập đã hết hạn.")

// resolveSession kiểm phiên trong cookie của r mà không ghi thân lỗi nào: thiếu hoặc hết hạn thì
// trả errSessionExpired (cookie đã bị xóa khi từng hợp lệ), không làm mới được thì trả lỗi gốc,
// ghi cookie mới lỗi thì trả lỗi đó kèm cookieWriteError. Token sắp hết hạn được làm mới và ghi
// cookie mới ngay kể cả khi bước sau lỗi.
func (s *server) resolveSession(w http.ResponseWriter, r *http.Request) (session.Data, error) {
	d, ok := s.deps.Sessions.Read(r)
	if !ok {
		return session.Data{}, errSessionExpired
	}
	if !d.SessionExpiresAt.After(time.Now()) {
		s.deps.Sessions.Clear(w)
		return session.Data{}, errSessionExpired
	}
	fresh, changed, err := s.deps.Refresher.Ensure(r.Context(), d)
	if errors.Is(err, session.ErrExpired) {
		s.deps.Sessions.Clear(w)
		return session.Data{}, errSessionExpired
	}
	if err != nil {
		return session.Data{}, err
	}
	if changed {
		if err := s.deps.Sessions.Write(w, fresh); err != nil {
			return session.Data{}, &cookieWriteError{err}
		}
	}
	return fresh, nil
}

// cookieWriteError đánh dấu lỗi ghi cookie phiên để writeAuthError log và ghi problem khác 503.
type cookieWriteError struct{ err error }

func (e *cookieWriteError) Error() string { return e.err.Error() }
func (e *cookieWriteError) Unwrap() error { return e.err }

// writeAuthError ghi lỗi của resolveSession (trừ errSessionExpired) cho authorized và GetSession:
// lỗi ghi cookie thì log Error và ghi nguyên lỗi, còn lại là identity không sẵn sàng thì 503.
func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	var cwe *cookieWriteError
	if errors.As(err, &cwe) {
		slog.Error("ghi cookie phiên", "error", cwe.err, "trace_id", httpx.TraceID(r.Context()))
		httpx.WriteProblem(w, r, cwe.err)
		return
	}
	unavailable(w, r, err)
}

// authorized kiểm phiên của r, ghi 401 session_expired khi thiếu hoặc hết hạn phiên
// và 503 khi identity không liên lạc được.
// Trả false kèm response đã ghi xong thì caller dừng ngay; cookie mới đã ghi vẫn đứng.
func (s *server) authorized(w http.ResponseWriter, r *http.Request) (session.Data, bool) {
	d, err := s.resolveSession(w, r)
	if err == nil {
		return d, true
	}
	if errors.Is(err, errSessionExpired) {
		httpx.WriteProblem(w, r, errSessionExpired)
	} else {
		writeAuthError(w, r, err)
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
	origBody := resp.Body
	defer func() { _ = origBody.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		p, ok := decodeProblem(resp)
		if !ok {
			unavailable(w, r, errors.New("identity trả "+resp.Status))
			return
		}
		if resp.StatusCode == http.StatusUnauthorized && p.Code != "step_up_required" {
			// Phiên không còn hợp lệ với identity: bỏ cookie đã ghi trong request này rồi xóa.
			w.Header().Del("Set-Cookie")
			s.deps.Sessions.Clear(w)
		}
		writeProblem(w, resp, p)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardBody+1))
	if err != nil {
		unavailable(w, r, err)
		return
	}
	if len(body) > maxForwardBody {
		unavailable(w, r, errors.New("identity trả body vượt giới hạn"))
		return
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err := write(resp); err != nil {
		unavailable(w, r, err)
		return
	}
}

// forwardToken gọi identity bằng refresh token của phiên đã qua authorized, không chen với lần làm
// mới phiên hay lệnh khác trên cùng token (session.Refresher.Use). Khi 2xx, readPair (nil khi lệnh
// không trả token) đọc cặp token mới để ghi vào cookie. Tab khác vừa làm mới phiên thì cookie chuyển
// sang phiên mới đó kể cả khi lệnh lỗi. Lỗi của identity đi qua relayMFA, lỗi liên lạc hay body hỏng
// thành 503. Trả false khi đã ghi lỗi; trả true thì caller ghi response thành công.
func (s *server) forwardToken(w http.ResponseWriter, r *http.Request,
	call func(ctx context.Context, d session.Data) (*http.Response, error),
	readPair func(*json.Decoder) (identity.TokenPair, error)) bool {
	d, ok := s.authorized(w, r)
	if !ok {
		return false
	}
	var resp *http.Response
	var pair *session.Data
	used, changed, err := s.deps.Refresher.Use(r.Context(), d, func(ctx context.Context, d session.Data) (*session.Data, error) {
		var err error
		if resp, err = call(ctx, d); err != nil {
			return nil, err
		}
		if readPair == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, nil
		}
		p, err := readPair(json.NewDecoder(io.LimitReader(resp.Body, maxIdentityBody)))
		if err != nil {
			return nil, err
		}
		pair = &session.Data{
			AccessToken:          p.AccessToken,
			AccessTokenExpiresAt: p.AccessTokenExpiresAt,
			RefreshToken:         p.RefreshToken,
			SessionExpiresAt:     p.SessionExpiresAt,
		}
		return pair, nil
	})
	if resp != nil {
		defer drain(resp)
	}
	if changed && !s.replaceSession(w, r, used) {
		return false
	}
	if err != nil {
		unavailable(w, r, err)
		return false
	}
	if s.relayMFA(w, r, resp) {
		return false
	}
	return pair == nil || s.replaceSession(w, r, *pair)
}

// decodeProblem đọc body lỗi của identity thành Problem; trả false khi không đọc được
// hay thiếu code. Body đọc tối đa maxIdentityBody.
func decodeProblem(resp *http.Response) (identity.Problem, bool) {
	var p identity.Problem
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		return p, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIdentityBody+1))
	if err != nil || len(body) > maxIdentityBody || json.Unmarshal(body, &p) != nil || p.Code == "" {
		return identity.Problem{}, false
	}
	return p, true
}

// writeProblem ghi p thành application/problem+json với đúng status của resp,
// kèm Retry-After của identity khi có.
func writeProblem(w http.ResponseWriter, resp *http.Response, p identity.Problem) {
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		w.Header().Set("Retry-After", ra)
	}
	p.Status, p.Type, p.Title = resp.StatusCode, "urn:minibox:error:"+p.Code, http.StatusText(resp.StatusCode)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(resp.StatusCode)
	_ = json.NewEncoder(w).Encode(p)
}
