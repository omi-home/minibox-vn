package cleanup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

// collector ghi lại thứ tự chạy của các job kèm thời điểm synctest.
type collector struct {
	events []string
}

func (c *collector) job(name string, err error) Job {
	return Job{Name: name, Run: func(context.Context) error {
		c.events = append(c.events, name+"@"+time.Now().UTC().Format(time.RFC3339))
		return err
	}}
}

// startRun chạy Run trong goroutine và báo đã xong qua ptr.
func startRun(done *bool, ctx context.Context, every time.Duration, jobs ...Job) {
	go func() {
		Run(ctx, every, jobs...)
		*done = true
	}()
}

func TestRunRunsImmediatelyAndEveryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &collector{}
		ctx, cancel := context.WithCancel(t.Context())
		var done bool
		startRun(&done, ctx, time.Hour, c.job("một", nil), c.job("hai", nil))
		synctest.Wait()
		if want := []string{"một@" + time.Now().UTC().Format(time.RFC3339), "hai@" + time.Now().UTC().Format(time.RFC3339)}; !reflect.DeepEqual(c.events, want) {
			t.Fatalf("chạy ngay lúc đầu: %v, muốn %v", c.events, want)
		}
		if done {
			t.Fatal("Run trả về khi ctx chưa hủy")
		}

		synctest.Sleep(time.Hour)
		synctest.Wait()
		want := []string{
			"một@2000-01-01T00:00:00Z", "hai@2000-01-01T00:00:00Z",
			"một@2000-01-01T01:00:00Z", "hai@2000-01-01T01:00:00Z",
		}
		if !reflect.DeepEqual(c.events, want) {
			t.Fatalf("sau 1 giờ: %v, muốn %v", c.events, want)
		}
		if done {
			t.Fatal("Run trả về khi ctx chưa hủy")
		}
		cancel()
		synctest.Wait()
		if !done {
			t.Fatal("Run không trả về khi ctx hủy")
		}
	})
}

func TestRunLogsErrorAndPanics(t *testing.T) {
	for _, c := range []struct {
		name   string
		faulty Job
	}{
		{"job trả lỗi", Job{Name: "một", Run: func(context.Context) error { return errors.New("boom") }}},
		{"job panic", Job{Name: "một", Run: func(context.Context) error { panic("boom") }}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var buf bytes.Buffer
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
				defer slog.SetDefault(old)

				run := &collector{}
				second := run.job("hai", nil)
				ctx, cancel := context.WithCancel(t.Context())
				var done bool
				startRun(&done, ctx, time.Hour, c.faulty, second)
				synctest.Wait()
				if want := []string{"hai@" + time.Now().UTC().Format(time.RFC3339)}; !reflect.DeepEqual(run.events, want) {
					t.Fatalf("job hai = %v, muốn vẫn chạy sau job một lỗi", run.events)
				}
				var m map[string]any
				if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
					t.Fatalf("log = %q: %v", buf.String(), err)
				}
				if m["level"] != "ERROR" {
					t.Errorf("log Error = %q: %s", m["level"], buf.String())
				}
				if name := m["job"]; name != "một" {
					t.Errorf("log mang tên job = %q, muốn một: %s", name, buf.String())
				}
				cancel()
				synctest.Wait()
				if !done {
					t.Fatal("Run không trả về khi ctx hủy")
				}
			})
		})
	}
}

func TestRunReturnsWhenContextCancelledBeforeStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &collector{}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var done bool
		startRun(&done, ctx, time.Hour, c.job("một", nil))
		synctest.Wait()
		if len(c.events) != 0 {
			t.Fatalf("job đã chạy khi ctx đã hủy từ trước: %v", c.events)
		}
		if !done {
			t.Fatal("Run không trả về")
		}
	})
}

func TestRunWithNoJobsReturnsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var done bool
		startRun(&done, ctx, time.Hour)
		synctest.Wait()
		if done {
			t.Fatal("Run không có job vẫn phải chờ ctx hủy")
		}
		cancel()
		synctest.Wait()
		if !done {
			t.Fatal("Run không có job không trả về khi ctx hủy")
		}
	})
}
