package api

import (
	"net/http"
	"strings"

	"minibox/pkg/apperr"
	"minibox/pkg/httpx"
)

var errOriginRejected = apperr.New(apperr.Forbidden, "origin_rejected", "Thiếu hoặc sai Origin.")

// requireOrigin chặn request ghi (mọi method trừ GET, HEAD, OPTIONS) có Origin thiếu
// hoặc khác origin của app admin, trước khi request tới handler hay identity.
func requireOrigin(origin string) func(http.Handler) http.Handler {
	origin = strings.TrimRight(origin, "/")
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if got := r.Header.Get("Origin"); origin == "" || got != origin {
					httpx.WriteProblem(w, r, errOriginRejected)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
