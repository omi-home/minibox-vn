package httpx

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"minibox/internal/testwait"
)

func TestServeDrainsInflight(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("xong"))
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, addr, h) }()

	type res struct {
		body string
		err  error
	}
	rc := make(chan res, 1)
	go func() {
		var resp *http.Response
		var err error
		ok := testwait.Poll(5*time.Second, 20*time.Millisecond, func() bool {
			resp, err = http.Get("http://" + addr + "/")
			return err == nil
		})
		if !ok {
			rc <- res{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		rc <- res{string(b), err}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request không tới handler")
	}
	cancel()
	// Chờ Serve bắt đầu tắt (kết nối mới bị từ chối) rồi mới nhả handler đang chạy.
	testwait.Until(t, 5*time.Second, "Serve bắt đầu tắt, kết nối mới bị từ chối", func() bool {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err != nil {
			return true
		}
		_ = conn.Close()
		return false
	})
	close(release)
	r := <-rc
	if r.err != nil || r.body != "xong" {
		t.Fatalf("request đang chạy bị cắt: %q %v", r.body, r.err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v", err)
	}
}
