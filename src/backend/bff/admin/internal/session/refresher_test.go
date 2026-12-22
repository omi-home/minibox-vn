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
	"time"

	"minibox/bff/admin/internal/clients/identity"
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
	for f.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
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
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		left := len(r.kept)
		r.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("kept result not dropped")
		}
		time.Sleep(time.Millisecond)
	}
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
	for f.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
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
