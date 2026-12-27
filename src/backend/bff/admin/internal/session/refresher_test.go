package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"minibox/bff/admin/internal/clients/identity"
	"minibox/internal/testwait"
)

var refNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// fakeIdentity giả lập POST /auth/refresh; các method khác không được gọi.
type fakeIdentity struct {
	identity.ClientInterface
	calls   atomic.Int32
	release chan struct{} // nếu khác nil, Refresh chờ kênh này đóng
	respond func(ctx context.Context, n int32) (*http.Response, error)
}

func (f *fakeIdentity) Refresh(ctx context.Context, body identity.RefreshJSONRequestBody, _ ...identity.RequestEditorFn) (*http.Response, error) {
	n := f.calls.Add(1)
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.respond(ctx, n)
}

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func okPair(_ context.Context, n int32) (*http.Response, error) {
	return jsonResp(http.StatusOK, fmt.Sprintf(`{
		"accessToken": "at-%d",
		"accessTokenExpiresAt": "2026-12-22T10:05:00Z",
		"refreshToken": "rt-%d",
		"sessionExpiresAt": "2026-12-22T18:00:00Z"
	}`, n, n)), nil
}

func staleData() Data {
	return Data{
		AccessToken:          "old-at",
		AccessTokenExpiresAt: refNow.Add(10 * time.Second),
		RefreshToken:         "old-rt",
		SessionExpiresAt:     refNow.Add(8 * time.Hour),
	}
}

func newTestRefresher(f *fakeIdentity) *Refresher {
	return NewRefresher(f, func() time.Time { return refNow })
}

// refresherCounts trả số khóa và số phiên giữ của r, đọc dưới r.mu vì hàm của time.AfterFunc ghi map dưới khóa đó.
func refresherCounts(r *Refresher) (locks, kept int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.locks), len(r.kept)
}

func TestRefresherFreshTokenSkipsIdentity(t *testing.T) {
	f := &fakeIdentity{respond: okPair}
	d := staleData()
	d.AccessTokenExpiresAt = refNow.Add(31 * time.Second)
	got, changed, err := newTestRefresher(f).Ensure(context.Background(), d)
	if err != nil || changed || got != d {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
	if n := f.calls.Load(); n != 0 {
		t.Fatalf("identity called %d times", n)
	}
}

func TestRefresherRefreshesNearExpiry(t *testing.T) {
	f := &fakeIdentity{respond: okPair}
	got, changed, err := newTestRefresher(f).Ensure(context.Background(), staleData())
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	want := Data{
		AccessToken:          "at-1",
		AccessTokenExpiresAt: time.Date(2026, 12, 22, 10, 5, 0, 0, time.UTC),
		RefreshToken:         "rt-1",
		SessionExpiresAt:     time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC),
	}
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		!got.AccessTokenExpiresAt.Equal(want.AccessTokenExpiresAt) ||
		!got.SessionExpiresAt.Equal(want.SessionExpiresAt) {
		t.Fatalf("got %+v", got)
	}
}

func TestRefresherConcurrentCallsShareOneRefresh(t *testing.T) {
	f := &fakeIdentity{respond: okPair, release: make(chan struct{})}
	r := newTestRefresher(f)
	const n = 20
	var wg sync.WaitGroup
	results := make([]Data, n)
	errs := make([]error, n)
	started := make(chan struct{}, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			results[i], _, errs[i] = r.Ensure(context.Background(), staleData())
		}()
	}
	for range n {
		<-started
	}
	// Chờ lần gọi identity đầu tiên rồi mới thả, để mọi goroutine kịp nhập chung.
	testwait.Until(t, 5*time.Second, "identity được gọi lần đầu", func() bool {
		return f.calls.Load() > 0
	})
	close(f.release)
	wg.Wait()
	if c := f.calls.Load(); c != 1 {
		t.Fatalf("identity called %d times", c)
	}
	for i := range n {
		if errs[i] != nil || results[i].RefreshToken != "rt-1" {
			t.Fatalf("call %d: %+v err=%v", i, results[i], errs[i])
		}
	}
}

func TestRefresherLateCallerGetsKeptResult(t *testing.T) {
	f := &fakeIdentity{respond: okPair}
	r := newTestRefresher(f)
	if _, _, err := r.Ensure(context.Background(), staleData()); err != nil {
		t.Fatal(err)
	}
	got, changed, err := r.Ensure(context.Background(), staleData())
	if err != nil || !changed || got.RefreshToken != "rt-1" {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
	if c := f.calls.Load(); c != 1 {
		t.Fatalf("identity called %d times", c)
	}
}

func TestRefresherKeptResultIsDropped(t *testing.T) {
	f := &fakeIdentity{respond: okPair}
	r := newTestRefresher(f)
	r.keep = time.Millisecond
	if _, _, err := r.Ensure(context.Background(), staleData()); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, 2*time.Second, "kept result bị bỏ", func() bool {
		_, left := refresherCounts(r)
		return left == 0
	})
	got, _, err := r.Ensure(context.Background(), staleData())
	if err != nil || got.RefreshToken != "rt-2" {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestRefresherCancelledCallerDoesNotBreakShared(t *testing.T) {
	f := &fakeIdentity{respond: okPair, release: make(chan struct{})}
	r := newTestRefresher(f)

	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan error, 1)
	go func() {
		_, _, err := r.Ensure(ctx, staleData())
		cancelled <- err
	}()
	testwait.Until(t, 5*time.Second, "identity được gọi lần đầu", func() bool {
		return f.calls.Load() > 0
	})
	other := make(chan error, 1)
	var otherData Data
	go func() {
		var err error
		otherData, _, err = r.Ensure(context.Background(), staleData())
		other <- err
	}()

	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller err=%v", err)
	}
	close(f.release)
	if err := <-other; err != nil || otherData.RefreshToken != "rt-1" {
		t.Fatalf("other caller %+v err=%v", otherData, err)
	}
	if c := f.calls.Load(); c != 1 {
		t.Fatalf("identity called %d times", c)
	}
}

func TestRefresherErrors(t *testing.T) {
	cases := map[string]struct {
		respond func(context.Context, int32) (*http.Response, error)
		want    error
	}{
		"401": {func(context.Context, int32) (*http.Response, error) {
			return jsonResp(http.StatusUnauthorized, `{"type":"urn:minibox:error:session_expired","code":"session_expired","title":"x","status":401}`), nil
		}, ErrExpired},
		"lỗi mạng": {func(context.Context, int32) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}, ErrUnavailable},
		"5xx": {func(context.Context, int32) (*http.Response, error) {
			return jsonResp(http.StatusBadGateway, `{}`), nil
		}, ErrUnavailable},
		"timeout": {func(ctx context.Context, _ int32) (*http.Response, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}, ErrUnavailable},
		"body hỏng": {func(context.Context, int32) (*http.Response, error) {
			return jsonResp(http.StatusOK, `{`), nil
		}, ErrUnavailable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeIdentity{respond: tc.respond}
			r := newTestRefresher(f)
			r.timeout = 10 * time.Millisecond
			got, changed, err := r.Ensure(context.Background(), staleData())
			if !errors.Is(err, tc.want) || changed || got != (Data{}) {
				t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
			}
		})
	}
}

func TestRefresherUnavailableIsNotKept(t *testing.T) {
	f := &fakeIdentity{}
	f.respond = func(ctx context.Context, n int32) (*http.Response, error) {
		if n == 1 {
			return jsonResp(http.StatusServiceUnavailable, `{}`), nil
		}
		return okPair(ctx, n)
	}
	r := newTestRefresher(f)
	if _, _, err := r.Ensure(context.Background(), staleData()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("first err=%v", err)
	}
	got, changed, err := r.Ensure(context.Background(), staleData())
	if err != nil || !changed || got.RefreshToken != "rt-2" {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
}

// trackedBody ghi lại số byte đã đọc và việc đóng body.
type trackedBody struct {
	r      io.Reader
	read   int
	closed bool
}

func (b *trackedBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read += n
	return n, err
}

func (b *trackedBody) Close() error { b.closed = true; return nil }

func TestRefresherDrainsNon200Body(t *testing.T) {
	cases := map[string]struct {
		status, size, wantRead int
	}{
		"5xx nhỏ đọc hết":    {http.StatusBadGateway, 1000, 1000},
		"401 nhỏ đọc hết":    {http.StatusUnauthorized, 1000, 1000},
		"5xx lớn dừng 64KiB": {http.StatusBadGateway, 200 << 10, 64 << 10},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := &trackedBody{r: strings.NewReader(strings.Repeat("x", tc.size))}
			f := &fakeIdentity{respond: func(context.Context, int32) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: body}, nil
			}}
			if _, _, err := newTestRefresher(f).Ensure(context.Background(), staleData()); err == nil {
				t.Fatal("want error")
			}
			if body.read != tc.wantRead || !body.closed {
				t.Fatalf("read=%d closed=%v", body.read, body.closed)
			}
		})
	}
}

// useResult là kết quả một lần gọi Use hoặc Ensure chạy trong goroutine riêng.
type useResult struct {
	data    Data
	changed bool
	err     error
	done    bool
}

// command là lệnh giả của Use: ghi phiên nhận được, chờ release (nil thì không chờ) rồi trả pair, err.
type command struct {
	got     []Data
	release chan struct{}
	pair    *Data
	err     error
}

func (c *command) call(_ context.Context, d Data) (*Data, error) {
	c.got = append(c.got, d)
	if c.release != nil {
		<-c.release
	}
	return c.pair, c.err
}

// goUse và goEnsure chỉ dùng trong synctest: đọc kết quả sau synctest.Wait.
func goUse(ctx context.Context, r *Refresher, d Data, c *command) *useResult {
	res := &useResult{}
	go func() {
		res.data, res.changed, res.err = r.Use(ctx, d, c.call)
		res.done = true
	}()
	return res
}

func goEnsure(ctx context.Context, r *Refresher, d Data) *useResult {
	res := &useResult{}
	go func() {
		res.data, res.changed, res.err = r.Ensure(ctx, d)
		res.done = true
	}()
	return res
}

// upgraded là phiên của staleData sau khi lệnh trả access token mới cho cùng refresh token.
func upgraded() Data {
	d := staleData()
	d.AccessToken = "mfa-at"
	d.AccessTokenExpiresAt = refNow.Add(5 * time.Minute)
	return d
}

func wantUse(t *testing.T, what string, res *useResult, at, rt string, changed bool) {
	t.Helper()
	if !res.done || res.err != nil || res.changed != changed || res.data.AccessToken != at || res.data.RefreshToken != rt {
		t.Fatalf("%s: %+v; muốn %s/%s changed=%v", what, *res, at, rt, changed)
	}
}

func wantCalls(t *testing.T, f *fakeIdentity, want int32) {
	t.Helper()
	if n := f.calls.Load(); n != want {
		t.Fatalf("identity làm mới %d lần, muốn %d", n, want)
	}
}

func TestUseWaitsForRunningRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair, release: make(chan struct{})}
		r := newTestRefresher(f)
		ensure := goEnsure(t.Context(), r, staleData())
		synctest.Wait()
		c := &command{}
		use := goUse(t.Context(), r, staleData(), c)
		synctest.Wait()
		if len(c.got) != 0 || use.done {
			t.Fatal("lệnh chạy khi lần làm mới chưa xong")
		}
		close(f.release)
		synctest.Wait()
		wantUse(t, "Ensure", ensure, "at-1", "rt-1", true)
		wantUse(t, "Use", use, "at-1", "rt-1", true)
		if len(c.got) != 1 || c.got[0] != use.data {
			t.Fatalf("lệnh nhận %+v, muốn đúng một lần với phiên mới", c.got)
		}
	})
}

// TestUseWaitsForRefreshOfCancelledCaller kiểm người làm mới bỏ đi thì lệnh vẫn chờ lần làm mới đang chạy.
func TestUseWaitsForRefreshOfCancelledCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair, release: make(chan struct{})}
		r := newTestRefresher(f)
		ctx, cancel := context.WithCancel(t.Context())
		ensure := goEnsure(ctx, r, staleData())
		synctest.Wait()
		cancel()
		c := &command{}
		use := goUse(t.Context(), r, staleData(), c)
		synctest.Wait()
		if !ensure.done || !errors.Is(ensure.err, context.Canceled) {
			t.Fatalf("Ensure bị hủy: %+v", *ensure)
		}
		if len(c.got) != 0 {
			t.Fatal("lệnh chạy khi lần làm mới chưa xong")
		}
		close(f.release)
		synctest.Wait()
		wantUse(t, "Use", use, "at-1", "rt-1", true)
	})
}

func TestUseWithoutRotationKeepsSession(t *testing.T) {
	r := newTestRefresher(&fakeIdentity{})
	c := &command{}
	got, changed, err := r.Use(t.Context(), staleData(), c.call)
	if err != nil || changed || got != staleData() {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
	if len(c.got) != 1 || c.got[0] != staleData() {
		t.Fatalf("lệnh nhận %+v", c.got)
	}
}

func TestEnsureTakesPairOfRunningCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair}
		r := newTestRefresher(f)
		pair := upgraded()
		c := &command{release: make(chan struct{}), pair: &pair}
		use := goUse(t.Context(), r, staleData(), c)
		synctest.Wait()
		ensure := goEnsure(t.Context(), r, staleData())
		synctest.Wait()
		if ensure.done {
			t.Fatal("Ensure không chờ lệnh đang chạy")
		}
		wantCalls(t, f, 0)
		close(c.release)
		synctest.Wait()
		wantUse(t, "Use", use, "old-at", "old-rt", false)
		wantUse(t, "Ensure", ensure, "mfa-at", "old-rt", true)
		wantCalls(t, f, 0)

		// Lệnh sau với cookie cũ cũng dùng access token mới nhất.
		next := &command{}
		wantUse(t, "Use sau", func() *useResult {
			res := goUse(t.Context(), r, staleData(), next)
			synctest.Wait()
			return res
		}(), "mfa-at", "old-rt", true)
	})
}

func TestEnsureRefreshesWhenCommandPairNearExpiry(t *testing.T) {
	f := &fakeIdentity{respond: okPair}
	r := newTestRefresher(f)
	pair := upgraded()
	pair.AccessTokenExpiresAt = refNow.Add(30 * time.Second)
	if _, _, err := r.Use(t.Context(), staleData(), (&command{pair: &pair}).call); err != nil {
		t.Fatal(err)
	}
	got, changed, err := r.Ensure(t.Context(), staleData())
	if err != nil || !changed || got.RefreshToken != "rt-1" {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
	wantCalls(t, f, 1)
}

func TestEnsureRefreshesAfterCommandWithoutPair(t *testing.T) {
	failed := errors.New("mất mạng")
	for name, cmdErr := range map[string]error{"lệnh lỗi": failed, "không có cặp mới": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeIdentity{respond: okPair}
				r := newTestRefresher(f)
				c := &command{release: make(chan struct{}), err: cmdErr}
				use := goUse(t.Context(), r, staleData(), c)
				synctest.Wait()
				ensure := goEnsure(t.Context(), r, staleData())
				synctest.Wait()
				close(c.release)
				synctest.Wait()
				if !use.done || !errors.Is(use.err, cmdErr) || use.data != staleData() {
					t.Fatalf("Use: %+v", *use)
				}
				wantUse(t, "Ensure", ensure, "at-1", "rt-1", true)
				wantCalls(t, f, 1)
			})
		})
	}
}

// TestUseErrorKeepsNewSession kiểm lệnh lỗi vẫn báo phiên đã xoay để người gọi ghi lại cookie.
func TestUseErrorKeepsNewSession(t *testing.T) {
	r := newTestRefresher(&fakeIdentity{respond: okPair})
	if _, _, err := r.Ensure(t.Context(), staleData()); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("mất mạng")
	got, changed, err := r.Use(t.Context(), staleData(), (&command{err: failed}).call)
	if !errors.Is(err, failed) || !changed || got.RefreshToken != "rt-1" {
		t.Fatalf("got %+v changed=%v err=%v", got, changed, err)
	}
}

func TestUseRunsCommandsOneByOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTestRefresher(&fakeIdentity{})
		wrong := errors.New("mã sai")
		first := &command{release: make(chan struct{}), err: wrong}
		second := &command{release: make(chan struct{})}
		a := goUse(t.Context(), r, staleData(), first)
		synctest.Wait()
		b := goUse(t.Context(), r, staleData(), second)
		synctest.Wait()
		if len(first.got) != 1 || len(second.got) != 0 {
			t.Fatalf("lệnh đã chạy: %d và %d, muốn 1 và 0", len(first.got), len(second.got))
		}
		close(first.release)
		synctest.Wait()
		if !a.done || !errors.Is(a.err, wrong) || len(second.got) != 1 || b.done {
			t.Fatalf("lệnh đầu %+v, lệnh sau đã chạy %d lần", *a, len(second.got))
		}
		close(second.release)
		synctest.Wait()
		wantUse(t, "lệnh sau", b, "old-at", "old-rt", false)
	})
}

// TestCancelledWaiterLeaves kiểm người đang chờ bị hủy thì về ngay, không chạy gì và không giữ khóa.
func TestCancelledWaiterLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair}
		r := newTestRefresher(f)
		running := &command{release: make(chan struct{})}
		goUse(t.Context(), r, staleData(), running)
		synctest.Wait()

		ctx, cancel := context.WithCancel(t.Context())
		waiting := &command{}
		use := goUse(ctx, r, staleData(), waiting)
		ensure := goEnsure(ctx, r, staleData())
		synctest.Wait()
		cancel()
		synctest.Wait()
		for name, res := range map[string]*useResult{"Use": use, "Ensure": ensure} {
			if !res.done || !errors.Is(res.err, context.Canceled) || res.changed || res.data != (Data{}) {
				t.Errorf("%s bị hủy: %+v", name, *res)
			}
		}
		close(running.release)
		synctest.Wait()
		if len(waiting.got) != 0 {
			t.Error("lệnh đã hủy vẫn chạy")
		}
		wantCalls(t, f, 0)

		after := goUse(t.Context(), r, staleData(), &command{})
		synctest.Wait()
		wantUse(t, "lệnh sau", after, "old-at", "old-rt", false)
	})
}

func TestDifferentSessionsDoNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTestRefresher(&fakeIdentity{respond: okPair})
		running := &command{release: make(chan struct{})}
		goUse(t.Context(), r, staleData(), running)
		synctest.Wait()
		other := staleData()
		other.RefreshToken = "other-rt"
		use := goUse(t.Context(), r, other, &command{})
		synctest.Wait()
		wantUse(t, "Use", use, "old-at", "other-rt", false)
		ensure := goEnsure(t.Context(), r, other)
		synctest.Wait()
		wantUse(t, "Ensure", ensure, "at-1", "rt-1", true)
		close(running.release)
	})
}

// TestUseLocksRotatedToken kiểm lệnh đi từ R1 sang R2 thì loại trừ với Ensure của R2,
// và Ensure của R1 sau đó nhận access token mới nhất.
func TestUseLocksRotatedToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair}
		r := newTestRefresher(f)
		rotated, _, err := r.Ensure(t.Context(), staleData())
		if err != nil {
			t.Fatal(err)
		}
		pair := rotated
		pair.AccessToken = "mfa-at"
		c := &command{release: make(chan struct{}), pair: &pair}
		use := goUse(t.Context(), r, staleData(), c)
		synctest.Wait()
		staleRotated := rotated
		staleRotated.AccessTokenExpiresAt = refNow
		ensure := goEnsure(t.Context(), r, staleRotated)
		synctest.Wait()
		if ensure.done {
			t.Fatal("Ensure của token mới không chờ lệnh")
		}
		close(c.release)
		synctest.Wait()
		wantUse(t, "Use", use, "at-1", "rt-1", true)
		wantUse(t, "Ensure R2", ensure, "mfa-at", "rt-1", true)
		old := goEnsure(t.Context(), r, staleData())
		synctest.Wait()
		wantUse(t, "Ensure R1", old, "mfa-at", "rt-1", true)
		wantCalls(t, f, 1)
	})
}

// TestKeptSessionHasOwnExpiry kiểm hạn của cặp cũ không xóa sớm phiên đã xoay sau nó,
// và không còn khóa hay phiên nào trong bộ nhớ khi hết hạn giữ.
func TestKeptSessionHasOwnExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair}
		start := time.Now()
		r := NewRefresher(f, func() time.Time { return refNow.Add(time.Since(start)) })
		pair := upgraded()
		pair.AccessTokenExpiresAt = refNow.Add(45 * time.Second)
		if _, _, err := r.Use(t.Context(), staleData(), (&command{pair: &pair}).call); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(20 * time.Second) // cặp của lệnh còn 25 giây: Ensure phải xoay
		for _, wait := range []time.Duration{0, 11 * time.Second} {
			synctest.Sleep(wait)
			got, _, err := r.Ensure(t.Context(), staleData())
			if err != nil || got.RefreshToken != "rt-1" {
				t.Fatalf("got %+v err=%v", got, err)
			}
			wantCalls(t, f, 1)
		}
		locks, kept := refresherCounts(r)
		if locks != 0 || kept != 1 {
			t.Fatalf("còn %d khóa, %d phiên; muốn 0 và 1", locks, kept)
		}
		synctest.Sleep(refreshKeep)
		if _, kept = refresherCounts(r); kept != 0 {
			t.Fatalf("còn %d phiên sau hạn giữ", kept)
		}
	})
}

// TestUseLeavesNoLock kiểm mọi đường ra (xong, lỗi, hủy, panic, Ensure bị hủy giữa chừng) đều bỏ khóa khỏi bộ nhớ.
func TestUseLeavesNoLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeIdentity{respond: okPair, release: make(chan struct{})}
		r := newTestRefresher(f)
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, _ = r.Use(t.Context(), staleData(), (&command{}).call)
		_, _, _ = r.Use(t.Context(), staleData(), (&command{err: errors.New("mã sai")}).call)
		_, _, _ = r.Use(cancelled, staleData(), (&command{}).call)
		func() {
			defer func() { _ = recover() }()
			_, _, _ = r.Use(t.Context(), staleData(), func(context.Context, Data) (*Data, error) { panic("hỏng") })
		}()
		if locks, _ := refresherCounts(r); locks != 0 {
			t.Fatalf("còn %d khóa sau các lệnh", locks)
		}
		ctx, stop := context.WithCancel(t.Context())
		goEnsure(ctx, r, staleData())
		synctest.Wait()
		stop()
		synctest.Wait()
		if locks, _ := refresherCounts(r); locks != 1 {
			t.Fatalf("còn %d khóa khi lần làm mới chung đang chạy, muốn 1", locks)
		}
		close(f.release)
		synctest.Wait()
		if locks, _ := refresherCounts(r); locks != 0 {
			t.Fatalf("còn %d khóa sau lần làm mới", locks)
		}
	})
}
