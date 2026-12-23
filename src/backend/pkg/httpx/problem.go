// Package httpx là nền HTTP dùng chung: lỗi RFC 9457, middleware, health và serve.
package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"minibox/pkg/apperr"
)

// problem là body application/problem+json theo RFC 9457.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
	Code   string `json:"code"`
}

// statusOf ánh xạ nhóm lỗi sang mã HTTP.
func statusOf(k apperr.Kind) int {
	switch k {
	case apperr.Validation:
		return http.StatusBadRequest
	case apperr.Unauthorized:
		return http.StatusUnauthorized
	case apperr.Forbidden:
		return http.StatusForbidden
	case apperr.NotFound:
		return http.StatusNotFound
	case apperr.Conflict:
		return http.StatusConflict
	case apperr.Gone:
		return http.StatusGone
	case apperr.Unavailable:
		return http.StatusServiceUnavailable
	case apperr.StepUpRequired:
		return http.StatusUnauthorized
	case apperr.TooManyRequests:
		return http.StatusTooManyRequests
	}
	return http.StatusInternalServerError
}

// WriteProblem ghi err thành application/problem+json. Lỗi apperr giữ mã và
// detail, và ghi Retry-After (làm tròn lên giây) khi có RetryAfter; body vượt
// giới hạn thành 413; mọi lỗi khác thành 500 không lộ chi tiết.
func WriteProblem(w http.ResponseWriter, r *http.Request, err error) {
	p := problem{Status: http.StatusInternalServerError, Code: "internal_error"}
	var ae *apperr.Error
	var mbe *http.MaxBytesError
	var retry time.Duration
	switch {
	case errors.As(err, &ae):
		if s := statusOf(ae.Kind); s != http.StatusInternalServerError {
			p.Status, p.Code, p.Detail = s, ae.Code, ae.Detail
		}
		if ae.RetryAfter > 0 {
			retry = ae.RetryAfter
		}
	case errors.As(err, &mbe):
		p.Status, p.Code = http.StatusRequestEntityTooLarge, "request_too_large"
	}
	p.Type = "urn:minibox:error:" + p.Code
	p.Title = http.StatusText(p.Status)
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(int64((retry+time.Second-1)/time.Second), 10))
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
