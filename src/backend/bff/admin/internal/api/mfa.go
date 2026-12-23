package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
	"minibox/bff/admin/internal/session"
	"minibox/pkg/httpx"
)

// EnrollMfa bắt đầu đăng ký MFA cho phiên hiện tại rồi chuyển secret và URI về trình duyệt.
// Response không đụng cookie và không chứa token.
func (s *server) EnrollMfa(w http.ResponseWriter, r *http.Request) {
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.EnrollMfa(ctx, bearer)
	}, func(resp *http.Response) error {
		var out identity.EnrollMFAResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(gen.EnrollMFAResponse(out))
	})
}

// ConfirmMfa xác nhận đăng ký MFA bằng mã TOTP đầu tiên: lấy refresh token từ phiên đã qua
// authorized, gửi kèm code tới identity, rồi ghi cặp token có MFA vào cookie mới và trả mã khôi phục.
// Mã sai giữ nguyên 400 mfa_code_invalid và cookie giữ nguyên.
func (s *server) ConfirmMfa(w http.ResponseWriter, r *http.Request) {
	var body gen.MFACodeRequest
	if !decodeBody(w, r, &body) {
		return
	}
	d, ok := s.authorized(w, r)
	if !ok {
		return
	}
	resp, err := s.deps.Identity.ConfirmMfa(r.Context(), identity.ConfirmMFARequest{RefreshToken: d.RefreshToken, Code: body.Code})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if s.relayMFA(w, r, resp) {
		return
	}
	var out identity.ConfirmMFAResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIdentityBody)).Decode(&out); err != nil {
		unavailable(w, r, err)
		return
	}
	if !s.writeSessionTokens(w, r, out.Tokens) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(gen.ConfirmMFAResponse{RecoveryCodes: out.RecoveryCodes})
}

// VerifyMfa xác minh MFA cho phiên hiện tại: lấy refresh token từ phiên đã qua authorized,
// gửi kèm code tới identity, rồi ghi cặp token có MFA vào cookie mới và trả 204 không body.
// Mã sai giữ nguyên 400 mfa_code_invalid và cookie giữ nguyên.
func (s *server) VerifyMfa(w http.ResponseWriter, r *http.Request) {
	var body gen.MFACodeRequest
	if !decodeBody(w, r, &body) {
		return
	}
	d, ok := s.authorized(w, r)
	if !ok {
		return
	}
	resp, err := s.deps.Identity.VerifyMfa(r.Context(), identity.VerifyMFARequest{RefreshToken: d.RefreshToken, Code: body.Code})
	if err != nil {
		unavailable(w, r, err)
		return
	}
	defer drain(resp)
	if s.relayMFA(w, r, resp) {
		return
	}
	var tokens identity.TokenPair
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIdentityBody)).Decode(&tokens); err != nil {
		unavailable(w, r, err)
		return
	}
	if !s.writeSessionTokens(w, r, tokens) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// relayMFA chuyển lỗi của identity cho confirm/verify như forward: lỗi problem được giữ nguyên
// status, mã và Retry-After; 401 khác step_up_required thì bỏ cookie vừa ghi lúc làm mới phiên rồi xóa.
// Response 2xx không ghi gì và trả false; không đọc được problem hay 5xx thành 503 giữ cookie.
func (s *server) relayMFA(w http.ResponseWriter, r *http.Request, resp *http.Response) bool {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return false
	}
	p, ok := decodeProblem(resp)
	if !ok {
		unavailable(w, r, errors.New("identity trả "+resp.Status))
		return true
	}
	if resp.StatusCode == http.StatusUnauthorized && p.Code != "step_up_required" {
		w.Header().Del("Set-Cookie")
		s.deps.Sessions.Clear(w)
	}
	writeProblem(w, resp, p)
	return true
}

// writeSessionTokens ghi cặp token identity vừa trả vào cookie phiên; lỗi ghi cookie được log
// và ghi problem nguyên lỗi, như Login. Trả false khi đã ghi lỗi.
func (s *server) writeSessionTokens(w http.ResponseWriter, r *http.Request, p identity.TokenPair) bool {
	err := s.deps.Sessions.Write(w, session.Data{
		AccessToken:          p.AccessToken,
		AccessTokenExpiresAt: p.AccessTokenExpiresAt,
		RefreshToken:         p.RefreshToken,
		SessionExpiresAt:     p.SessionExpiresAt,
	})
	if err != nil {
		slog.Error("ghi cookie phiên", "error", err, "trace_id", httpx.TraceID(r.Context()))
		httpx.WriteProblem(w, r, err)
		return false
	}
	return true
}
