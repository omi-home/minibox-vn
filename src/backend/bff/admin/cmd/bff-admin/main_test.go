package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"minibox/pkg/httpx"
)

var validKey = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

func exec(t *testing.T, args ...string) (code int, stderr string) {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var o, e bytes.Buffer
	code = run(context.Background(), args, &o, &e)
	stderr = e.String()
	assertJSONLines(t, stderr)
	return code, stderr
}

// assertJSONLines đảm bảo mỗi dòng không rỗng trong s là một đối tượng JSON.
func assertJSONLines(t *testing.T, s string) {
	t.Helper()
	for _, line := range strings.Split(s, "\n") {
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Errorf("dòng stderr không phải JSON: %q: %v", line, err)
		}
	}
}

func setConfig(t *testing.T, url, origin, key string) {
	t.Helper()
	t.Setenv("IDENTITY_URL", url)
	t.Setenv("ADMIN_ORIGIN", origin)
	t.Setenv("ADMIN_SESSION_KEY", key)
}

func TestMissingConfigNamesEveryVariable(t *testing.T) {
	setConfig(t, "", "", "")
	code, errOut := exec(t)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	for _, name := range []string{"IDENTITY_URL", "ADMIN_ORIGIN", "ADMIN_SESSION_KEY"} {
		if !strings.Contains(errOut, name) {
			t.Errorf("stderr %q không nêu %s", errOut, name)
		}
	}
}

func TestBadSessionKeyExits(t *testing.T) {
	for name, key := range map[string]string{
		"không phải base64": "!!!không-phải-base64!!!",
		"thiếu byte":        base64.StdEncoding.EncodeToString(make([]byte, 16)),
	} {
		t.Run(name, func(t *testing.T) {
			setConfig(t, "http://identity:8080", "https://admin.minibox.test", key)
			code, errOut := exec(t)
			if code != 1 || !strings.Contains(errOut, "ADMIN_SESSION_KEY") {
				t.Fatalf("code = %d, stderr = %q", code, errOut)
			}
			if strings.Contains(errOut, key) {
				t.Errorf("stderr lộ khóa: %q", errOut)
			}
		})
	}
}

func TestBadFlagExits(t *testing.T) {
	if code, _ := exec(t, "--khong-co"); code != 2 {
		t.Fatalf("code = %d", code)
	}
}

func TestHandlerFromConfigServesSession(t *testing.T) {
	setConfig(t, "http://127.0.0.1:1", "https://admin.minibox.test", validKey)
	h, err := newHandler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"anonymous"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("logout không Origin: %d", rec.Code)
	}
}

func TestHealthcheck(t *testing.T) {
	setConfig(t, "", "", "") // không cần cấu hình
	srv := httptest.NewServer(httpx.Health(nil))
	prev := healthURL
	healthURL = srv.URL + "/health/ready"
	t.Cleanup(func() { healthURL = prev })
	if code, errOut := exec(t, "--healthcheck"); code != 0 {
		t.Fatalf("server chạy: code = %d, stderr = %q", code, errOut)
	}
	srv.Close()
	if code, _ := exec(t, "--healthcheck"); code != 1 {
		t.Fatalf("server dừng: code = %d, muốn 1", code)
	}
}

func TestHealthcheckNotReady(t *testing.T) {
	srv := httptest.NewServer(httpx.Health(func(context.Context) error { return errors.New("không sẵn sàng") }))
	defer srv.Close()
	prev := healthURL
	healthURL = srv.URL + "/health/ready"
	t.Cleanup(func() { healthURL = prev })
	if code, _ := exec(t, "--healthcheck"); code != 1 {
		t.Fatalf("code = %d, muốn 1", code)
	}
}
