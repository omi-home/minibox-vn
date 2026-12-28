package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestWriteRequiresOrigin(t *testing.T) {
	paths := map[string]string{
		"/api/auth/login":    loginBody,
		"/api/auth/activate": `{"token":"tok","password":"mật khẩu đủ dài"}`,
		"/api/auth/logout":   "",
	}
	origins := map[string]func(*http.Request){
		"thiếu":       func(r *http.Request) { r.Header.Del("Origin") },
		"sai":         func(r *http.Request) { r.Header.Set("Origin", "https://evil.test") },
		"null":        func(r *http.Request) { r.Header.Set("Origin", "null") },
		"khác cổng":   func(r *http.Request) { r.Header.Set("Origin", testOrigin+":8443") },
		"khác scheme": func(r *http.Request) { r.Header.Set("Origin", strings.Replace(testOrigin, "https", "http", 1)) },
	}
	for p, body := range paths {
		for name, edit := range origins {
			t.Run(p+" "+name, func(t *testing.T) {
				e := newEnv(t)
				c := e.cookie(t, freshData())
				res := e.do(t, "POST", p, body, func(r *http.Request) { edit(r); r.AddCookie(c) })
				wantNoSetCookie(t, res)
				wantProblem(t, res, http.StatusForbidden, "origin_rejected")
				if n := e.f.total(); n != 0 {
					t.Errorf("gọi identity %d lần", n)
				}
			})
		}
	}
}
