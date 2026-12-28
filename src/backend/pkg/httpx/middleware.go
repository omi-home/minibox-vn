package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type ctxKey struct{}

// TraceID trả trace_id của request, hoặc chuỗi rỗng khi chưa qua RequestLog.
func TraceID(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(string)
	return s
}

// WithTraceparent đặt trace_id của ctx lấy từ header traceparent (W3C), thiếu hoặc sai thì sinh mới.
func WithTraceparent(ctx context.Context, traceparent string) context.Context {
	return context.WithValue(ctx, ctxKey{}, traceFrom(traceparent))
}

// Traceparent trả header traceparent W3C mang trace_id của ctx với span_id mới;
// ctx chưa có trace thì sinh trace_id mới.
func Traceparent(ctx context.Context) string {
	trace := TraceID(ctx)
	if trace == "" {
		trace = randomHex(16)
	}
	return "00-" + trace + "-" + randomHex(8) + "-01"
}

// traceFrom lấy trace_id từ header traceparent (W3C), thiếu hoặc sai thì sinh mới.
func traceFrom(h string) string {
	parts := strings.Split(h, "-")
	if len(parts) == 4 && len(parts[1]) == 32 && parts[1] != strings.Repeat("0", 32) {
		if _, err := hex.DecodeString(parts[1]); err == nil {
			return strings.ToLower(parts[1])
		}
	}
	return randomHex(16)
}

// randomHex trả n byte ngẫu nhiên dạng hex.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// statusWriter ghi nhớ mã trạng thái đã gửi.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap cho phép http.ResponseController truy cập writer gốc.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// RequestLog log mỗi request bằng slog.Default: method, path, status, aborted,
// thời gian và trace_id. Request bị panic được log status 500 với aborted=true
// rồi panic được ném tiếp. Request tới /health/live và /health/ready không được log. Không log query string, Authorization hay Cookie. Đặt ngoài Recover.
func RequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health/live" || r.URL.Path == "/health/ready" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		r = r.WithContext(WithTraceparent(r.Context(), r.Header.Get("traceparent")))
		trace := TraceID(r.Context())
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v != nil {
				sw.status = http.StatusInternalServerError
			} else if sw.status == 0 {
				sw.status = http.StatusOK
			}
			slog.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", sw.status,
				"aborted", v != nil,
				"duration_ms", time.Since(start).Milliseconds(),
				"trace_id", trace,
			)
			if v != nil {
				panic(v)
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// Recover biến panic thành 500 application/problem+json, không lộ chi tiết.
// Nếu handler đã ghi header hoặc body thì ngắt kết nối bằng http.ErrAbortHandler.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			slog.Error("panic", "panic", v, "trace_id", TraceID(r.Context()))
			if sw.status != 0 {
				panic(http.ErrAbortHandler)
			}
			WriteProblem(w, r, nil)
		}()
		next.ServeHTTP(sw, r)
	})
}

// LimitBody giới hạn body tối đa n byte; vượt quá thì trả 413.
func LimitBody(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > n {
				WriteProblem(w, r, &http.MaxBytesError{Limit: n})
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, n)
			next.ServeHTTP(w, r)
		})
	}
}
