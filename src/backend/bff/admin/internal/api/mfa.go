package api

import (
	"context"
	"encoding/json"
	"errors"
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

// ConfirmMfa xác nhận đăng ký MFA bằng mã TOTP đầu tiên: gửi refresh token của phiên kèm code
// tới identity qua forwardToken, rồi ghi cặp token có MFA vào cookie mới và trả mã khôi phục.
// Mã sai giữ nguyên 400 mfa_code_invalid và phiên giữ nguyên.
func (s *server) ConfirmMfa(w http.ResponseWriter, r *http.Request) {
	var body gen.MFACodeRequest
	if !decodeBody(w, r, &body) {
		return
	}
	var out identity.ConfirmMFAResponse
	if !s.forwardToken(w, r, func(ctx context.Context, d session.Data) (*http.Response, error) {
		return s.deps.Identity.ConfirmMfa(ctx, identity.ConfirmMFARequest{RefreshToken: d.RefreshToken, Code: body.Code})
	}, func(dec *json.Decoder) (identity.TokenPair, error) {
		err := dec.Decode(&out)
		return out.Tokens, err
	}) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(gen.ConfirmMFAResponse{RecoveryCodes: out.RecoveryCodes})
}

// VerifyMfa xác minh MFA cho phiên hiện tại: gửi refresh token của phiên kèm code tới identity
// qua forwardToken, rồi ghi cặp token có MFA vào cookie mới và trả 204 không body.
// Mã sai giữ nguyên 400 mfa_code_invalid và phiên giữ nguyên.
func (s *server) VerifyMfa(w http.ResponseWriter, r *http.Request) {
	var body gen.MFACodeRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if !s.forwardToken(w, r, func(ctx context.Context, d session.Data) (*http.Response, error) {
		return s.deps.Identity.VerifyMfa(ctx, identity.VerifyMFARequest{RefreshToken: d.RefreshToken, Code: body.Code})
	}, func(dec *json.Decoder) (pair identity.TokenPair, err error) {
		err = dec.Decode(&pair)
		return pair, err
	}) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// relayMFA chuyển lỗi của identity cho forwardToken như forward: lỗi problem được giữ nguyên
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

// replaceSession ghi d vào cookie phiên, thay cookie đã ghi trong request này; lỗi ghi cookie được
// log và ghi problem nguyên lỗi, như Login, và cookie đã ghi trước đó vẫn đứng. Trả false khi đã ghi lỗi.
func (s *server) replaceSession(w http.ResponseWriter, r *http.Request, d session.Data) bool {
	if err := s.deps.Sessions.Write(w, d); err != nil {
		slog.Error("ghi cookie phiên", "error", err, "trace_id", httpx.TraceID(r.Context()))
		httpx.WriteProblem(w, r, err)
		return false
	}
	set := w.Header()["Set-Cookie"]
	w.Header()["Set-Cookie"] = set[len(set)-1:]
	return true
}
