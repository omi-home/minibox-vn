package testwait

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPollStopsAtFirstSuccess(t *testing.T) {
	calls := 0
	start := time.Now()
	if !Poll(10*time.Second, 10*time.Second, func() bool {
		calls++
		return true
	}) {
		t.Fatal("Poll trả false khi done đúng ngay từ đầu")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Poll chờ %s mới hỏi lần đầu, muốn hỏi ngay", elapsed)
	}
	if calls != 1 {
		t.Fatalf("done được gọi %d lần, muốn đúng 1", calls)
	}
}

func TestPollAsksAgainUntilTrue(t *testing.T) {
	calls := 0
	if !Poll(time.Second, time.Millisecond, func() bool {
		calls++
		return calls == 3
	}) {
		t.Fatal("Poll trả false dù done đúng ở lần hỏi thứ ba")
	}
	if calls != 3 {
		t.Fatalf("done được gọi %d lần, muốn 3", calls)
	}
}

func TestPollGivesUpAtTimeout(t *testing.T) {
	calls := 0
	if Poll(20*time.Millisecond, 5*time.Millisecond, func() bool {
		calls++
		return false
	}) {
		t.Fatal("Poll trả true dù done không bao giờ đúng")
	}
	if calls < 2 {
		t.Fatalf("done chỉ được hỏi %d lần, muốn hỏi lại cho tới hết giờ", calls)
	}
}

// fakeTB nhúng testing.TB chỉ để thỏa mãn interface; Helper và Fatalf được
// ghi lại, các phương thức còn lại không dùng tới.
type fakeTB struct {
	testing.TB
	fatal string
}

func (f *fakeTB) Helper() {}

func (f *fakeTB) Fatalf(format string, args ...any) {
	f.fatal = fmt.Sprintf(format, args...)
}

func TestUntilFailsWithWhatWhenOutOfTime(t *testing.T) {
	tb := &fakeTB{}
	Until(tb, 10*time.Millisecond, "cổng 5432 mở", func() bool { return false })
	if !strings.Contains(tb.fatal, "cổng 5432 mở") {
		t.Fatalf("Fatalf không nêu what, nhận %q", tb.fatal)
	}
	if !strings.Contains(tb.fatal, "10ms") {
		t.Fatalf("Fatalf không nêu timeout, nhận %q", tb.fatal)
	}
}
