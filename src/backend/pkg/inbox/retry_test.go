package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"minibox/pkg/httpx"
)

var (
	errHandler = errors.New("handler lỗi")
	errLast    = errors.New("handler lỗi lần cuối")
	errPing    = errors.New("DB không trả lời")
)

// script là hàm xử lý và ping giả: lần gọi thứ i trả phần tử thứ i, hết danh
// sách thì trả nil. Thời điểm mỗi lần gọi được ghi lại, tính từ start.
type script struct {
	start    time.Time
	results  []error
	pingErrs []error
	runs     []time.Duration
	pings    []time.Duration
}

func (s *script) handle(context.Context, Message) error {
	s.runs = append(s.runs, time.Since(s.start))
	return nth(s.results, len(s.runs))
}

func (s *script) ping(context.Context) error {
	s.pings = append(s.pings, time.Since(s.start))
	return nth(s.pingErrs, len(s.pings))
}

// nth trả lỗi thứ n, đếm từ 1; hết danh sách thì trả nil.
func nth(errs []error, n int) error {
	if n > len(errs) {
		return nil
	}
	return errs[n-1]
}

// wantTimes so thời điểm của từng lần gọi, tính bằng giây.
func wantTimes(t *testing.T, name string, got []time.Duration, seconds ...int) {
	t.Helper()
	var want []time.Duration
	for _, s := range seconds {
		want = append(want, time.Duration(s)*time.Second)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s lúc %v, muốn %v", name, got, want)
	}
}

// captureLogs chuyển log mặc định sang bộ đệm JSON cho tới hết test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// logRecords đọc các dòng log, bỏ time và msg.
func logRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.Lines(buf.String()) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log = %q: %v", line, err)
		}
		delete(record, "time")
		delete(record, "msg")
		records = append(records, record)
	}
	return records
}

// warning là dòng log Warn mong đợi của message(firstID, ...).
func warning(attempts int, err string) map[string]any {
	return map[string]any{
		"level": "WARN", "message_id": firstID.String(), "event": testEvent,
		"trace_id": testTraceID, "attempt_count": float64(attempts), "err": err,
	}
}

func TestRetrySucceedsAfterFourFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{start: time.Now(), results: []error{errHandler, errHandler, errHandler, errHandler}}
		if err := retry(t.Context(), message(firstID, "Ánh"), s.handle, s.ping); err != nil {
			t.Errorf("err = %v, muốn nil", err)
		}
		// Các lần chờ: 1s, 5s, 30s, 2m.
		wantTimes(t, "handler chạy", s.runs, 0, 1, 6, 36, 156)
	})
}

func TestRetryDeadLettersAfterFiveFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{start: time.Now(), results: []error{errHandler, errHandler, errHandler, errHandler, errLast}}
		err := retry(t.Context(), message(firstID, "Ánh"), s.handle, s.ping)
		if !errors.Is(err, ErrDeadLetter) || !errors.Is(err, errLast) {
			t.Errorf("err = %v, muốn ErrDeadLetter bọc lỗi cuối", err)
		}
		wantTimes(t, "handler chạy", s.runs, 0, 1, 6, 36, 156)
		if took := time.Since(s.start); took != 156*time.Second {
			t.Errorf("trả về sau %v, muốn ngay sau lần lỗi thứ năm", took)
		}
	})
}

// TestRetryMalformedSkipsWaiting kiểm message không đọc được bị loại ngay, kể
// cả khi ping đang lỗi.
func TestRetryMalformedSkipsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := captureLogs(t)
		malformed := errors.Join(errHandler, ErrMalformed)
		s := &script{start: time.Now(), results: []error{malformed}, pingErrs: []error{errPing}}
		err := retry(t.Context(), message(firstID, "Ánh"), s.handle, s.ping)
		if !errors.Is(err, ErrDeadLetter) || !errors.Is(err, ErrMalformed) {
			t.Errorf("err = %v, muốn ErrDeadLetter bọc ErrMalformed", err)
		}
		wantTimes(t, "handler chạy", s.runs, 0)
		if took := time.Since(s.start); took != 0 {
			t.Errorf("trả về sau %v, muốn không chờ", took)
		}
		if got := logRecords(t, logs); len(got) != 1 || got[0]["level"] != "WARN" || got[0]["attempt_count"] != 1.0 {
			t.Errorf("log = %v, muốn một dòng Warn", got)
		}
	})
}

// panicInHandler là hàm mà stack trong lỗi phải nêu tên.
func panicInHandler() { panic("boom") }

func TestRetryCountsPanicAsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{start: time.Now()}
		err := retry(t.Context(), message(firstID, "Ánh"), func(ctx context.Context, m Message) error {
			_ = s.handle(ctx, m)
			panicInHandler()
			return nil
		}, s.ping)
		if !errors.Is(err, ErrDeadLetter) {
			t.Errorf("err = %v, muốn ErrDeadLetter", err)
		}
		wantPanicError(t, err)
		wantTimes(t, "handler chạy", s.runs, 0, 1, 6, 36, 156)
	})
}

// wantPanicError kiểm err mang giá trị panic và nơi panic, không mang body "Ánh".
func wantPanicError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, muốn lỗi của panic")
	}
	for _, want := range []string{"boom", "panicInHandler", "retry_test.go:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, muốn có %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "Ánh") {
		t.Errorf("err = %v, không được có body", err)
	}
}

// TestRetryWaitsForDatabase cho mất DB ở lần chạy đầu và ngay trước lần lỗi thứ
// năm: message vẫn có đủ năm lần lỗi, và mỗi lần mất DB lại chờ từ 1 giây.
func TestRetryWaitsForDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{
			start: time.Now(),
			results: []error{errHandler, errHandler, errHandler, errHandler, errHandler,
				errHandler, errLast},
			pingErrs: []error{errPing, nil, nil, nil, nil, nil,
				errPing, errPing, errPing, errPing, errPing, errPing, errPing},
		}
		err := retry(t.Context(), message(firstID, "Ánh"), s.handle, s.ping)
		if !errors.Is(err, ErrDeadLetter) || !errors.Is(err, errLast) {
			t.Errorf("err = %v, muốn ErrDeadLetter bọc lỗi sau khi DB trở lại", err)
		}
		// Chờ DB từ giây 0: 1s; từ giây 157: 1s, 2s, 4s, 8s, 16s, 30s, 30s.
		wantTimes(t, "ping", s.pings, 0, 1, 1, 2, 7, 37, 157, 158, 160, 164, 172, 188, 218, 248, 248)
		wantTimes(t, "handler chạy", s.runs, 0, 1, 2, 7, 37, 157, 248)
	})
}

func TestRetryReturnsContextErrorWhenCancelled(t *testing.T) {
	for _, c := range []struct {
		name     string
		pingErrs []error
	}{
		{"đang chờ thử lại", nil},
		{"đang chờ DB", []error{errPing}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := &script{start: time.Now(), results: []error{errHandler}, pingErrs: c.pingErrs}
				done := make(chan error, 1)
				go func() { done <- retry(ctx, message(firstID, "Ánh"), s.handle, s.ping) }()
				synctest.Wait() // retry đang nằm trong lần chờ đầu
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, ErrDeadLetter) {
					t.Errorf("err = %v, muốn context.Canceled, không phải ErrDeadLetter", err)
				}
				if took := time.Since(s.start); took != 0 {
					t.Errorf("trả về sau %v, muốn ngay khi hủy", took)
				}
				wantTimes(t, "handler chạy", s.runs, 0)
			})
		})
	}
}

// TestRetryCancelledInHandler kiểm lỗi do đang dừng không bị tính hay ghi log,
// kể cả khi handler bọc nó thành ErrMalformed.
func TestRetryCancelledInHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := captureLogs(t)
		ctx, cancel := context.WithCancel(t.Context())
		s := &script{start: time.Now()}
		err := retry(ctx, message(firstID, "Ánh"), func(ctx context.Context, m Message) error {
			cancel()
			return errors.Join(ErrMalformed, ctx.Err())
		}, s.ping)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrDeadLetter) {
			t.Errorf("err = %v, muốn context.Canceled, không phải ErrDeadLetter", err)
		}
		wantTimes(t, "ping", s.pings)
		if got := logRecords(t, logs); len(got) != 0 {
			t.Errorf("log = %v, muốn không có", got)
		}
	})
}

// TestRetryCancelledInPing kiểm đang dừng không bị ghi nhầm thành mất DB hay
// message lỗi, dù ping trả gì.
func TestRetryCancelledInPing(t *testing.T) {
	for _, c := range []struct {
		name    string
		pingErr error
	}{
		{"ping lỗi", errPing},
		{"ping đạt", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logs := captureLogs(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := &script{start: time.Now(), results: []error{errHandler}}
				err := retry(ctx, message(firstID, "Ánh"), s.handle, func(context.Context) error {
					cancel()
					return c.pingErr
				})
				if !errors.Is(err, context.Canceled) || errors.Is(err, ErrDeadLetter) {
					t.Errorf("err = %v, muốn context.Canceled, không phải ErrDeadLetter", err)
				}
				wantTimes(t, "handler chạy", s.runs, 0)
				if got := logRecords(t, logs); len(got) != 0 {
					t.Errorf("log = %v, muốn không có", got)
				}
			})
		})
	}
}

// TestRetryLogsEachFailure so trọn từng dòng log, nên body lọt vào log cũng bị lộ.
func TestRetryLogsEachFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := captureLogs(t)
		s := &script{
			start:    time.Now(),
			results:  []error{errHandler, errHandler, errLast},
			pingErrs: []error{nil, errPing},
		}
		m := message(firstID, "Ánh")
		if err := retry(httpx.WithTraceparent(t.Context(), m.Traceparent), m, s.handle, s.ping); err != nil {
			t.Fatal(err)
		}
		outage := warning(1, errHandler.Error())
		outage["ping_err"] = errPing.Error()
		want := []map[string]any{warning(1, errHandler.Error()), outage, warning(2, errLast.Error())}
		if got := logRecords(t, logs); !reflect.DeepEqual(got, want) {
			t.Errorf("log = %v, muốn %v", got, want)
		}
	})
}
