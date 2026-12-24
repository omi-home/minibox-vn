// Package testwait là helper chờ dùng chung cho test.
package testwait

import (
	"testing"
	"time"
)

// Poll hỏi done ngay, rồi hỏi lại sau mỗi every tới khi done đúng (trả true)
// hoặc hết timeout (trả false).
func Poll(timeout, every time.Duration, done func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		//nolint:forbidigo // nhịp hỏi của helper chờ dùng chung
		time.Sleep(every)
	}
}

// Until chờ tới khi done đúng, mỗi 5ms hỏi một lần; hết timeout thì báo
// Fatalf với what.
func Until(tb testing.TB, timeout time.Duration, what string, done func() bool) {
	tb.Helper()
	if !Poll(timeout, 5*time.Millisecond, done) {
		tb.Fatalf("hết %s mà chưa thấy: %s", timeout, what)
	}
}
