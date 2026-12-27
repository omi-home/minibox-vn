package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"

	"minibox/bff/admin/internal/clients/identity"
)

const (
	refreshBefore  = 30 * time.Second
	refreshTimeout = 5 * time.Second
	refreshKeep    = 30 * time.Second
	maxDrain       = 64 << 10
)

// Trọng số khóa của một refresh token: các Ensure giữ chung, mỗi lệnh của Use giữ một mình.
const (
	lockShared    = 1
	lockExclusive = 1 << 30
)

// ErrExpired báo phiên đã hết hiệu lực: identity từ chối refresh token, người dùng phải đăng nhập lại.
var ErrExpired = errors.New("session: phiên đã hết hạn")

// ErrUnavailable báo không làm mới được phiên vì identity lỗi, chậm hoặc không liên lạc được; có thể thử lại.
var ErrUnavailable = errors.New("session: identity không sẵn sàng")

// Refresher làm mới access token sắp hết hạn, gom các lần làm mới đồng thời của cùng một phiên thành một.
// Các cặp đã làm mới chỉ sống trong một process; shortcut: bff-admin chạy một replica cho tới khi chuyển sang lưu trữ dùng chung.
type Refresher struct {
	client  identity.ClientInterface
	now     func() time.Time
	group   singleflight.Group
	timeout time.Duration
	keep    time.Duration

	mu    sync.Mutex
	kept  map[string]*Data      // SHA-256 của refresh token đã gửi → phiên mới nhất nhận được
	locks map[string]*tokenLock // SHA-256 của refresh token → khóa, chỉ có khi đang có người dùng
}

// tokenLock là khóa của một refresh token; users đếm người đang giữ hoặc chờ, được bảo vệ bởi Refresher.mu.
type tokenLock struct {
	sem   *semaphore.Weighted
	users int
}

// NewRefresher tạo Refresher gọi identity qua client và lấy giờ hiện tại từ now.
func NewRefresher(client identity.ClientInterface, now func() time.Time) *Refresher {
	return &Refresher{
		client:  client,
		now:     now,
		timeout: refreshTimeout,
		keep:    refreshKeep,
		kept:    map[string]*Data{},
		locks:   map[string]*tokenLock{},
	}
}

// Ensure trả d nguyên vẹn khi access token còn trên 30 giây; nếu không, trả phiên đã làm mới với changed = true.
// Các lần gọi cùng refresh token trong lúc đang làm mới hoặc trong 30 giây sau đó nhận chung một kết quả.
// Ensure chờ lệnh của Use đang chạy trên cùng refresh token; lệnh trả access token mới còn hạn thì dùng luôn, không xoay nữa.
// Giới hạn: nếu identity đã xoay token mà phản hồi bị mất (timeout, lỗi mạng), lần sau dùng lại token cũ bị thu hồi và người dùng phải đăng nhập lại.
func (r *Refresher) Ensure(ctx context.Context, d Data) (fresh Data, changed bool, err error) {
	if !r.nearExpiry(d) {
		return d, false, nil
	}
	key := tokenKey(d.RefreshToken)
	unlock, err := r.lock(ctx, key, lockShared)
	if err != nil {
		return Data{}, false, err
	}

	ch := r.group.DoChan(key, func() (any, error) {
		if got, ok := r.latest(d); ok && (got.RefreshToken != d.RefreshToken || !r.nearExpiry(got)) {
			return got, nil
		}
		// Context riêng: một người gọi bị hủy không được làm hỏng lần làm mới chung.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
		defer cancel()
		got, err := r.refresh(cctx, d.RefreshToken)
		if err != nil {
			return nil, err
		}
		r.keepLatest(key, got)
		return got, nil
	})
	select {
	case res := <-ch:
		unlock()
		if res.Err != nil {
			return Data{}, false, res.Err
		}
		return res.Val.(Data), true, nil
	case <-ctx.Done():
		// Lần làm mới chung vẫn chạy: giữ phần khóa tới khi nó xong để không lệnh nào chen vào.
		go func() {
			<-ch
			unlock()
		}()
		return Data{}, false, ctx.Err()
	}
}

// Use chạy call, một lệnh gọi identity bằng refresh token của d, khi không có lần làm mới hay lệnh nào khác
// đang dùng token đó. call nhận phiên mới nhất: nếu tab khác vừa xoay token hoặc lấy access token mới thì
// changed = true và used là phiên đó, kể cả khi call lỗi, để người gọi ghi lại cookie.
// call trả cặp token mới (nil khi không có) để Ensure đang chờ dùng chung; lỗi của call chỉ trả cho người gọi này.
// ctx bị hủy lúc đang chờ thì call không chạy.
func (r *Refresher) Use(ctx context.Context, d Data, call func(ctx context.Context, d Data) (*Data, error)) (used Data, changed bool, err error) {
	used = d
	for {
		key := tokenKey(used.RefreshToken)
		unlock, err := r.lock(ctx, key, lockExclusive)
		if err != nil {
			return Data{}, false, err
		}
		got, ok := r.latest(used)
		if ok && got.RefreshToken != used.RefreshToken {
			// Token đã xoay: nhả khóa của token cũ rồi khóa token mới, không giữ hai khóa cùng lúc.
			unlock()
			used, changed = got, true
			continue
		}
		defer unlock()
		if ok {
			used, changed = got, true
		}
		pair, err := call(ctx, used)
		if err != nil {
			return used, changed, err
		}
		if pair != nil {
			r.keepLatest(key, *pair)
		}
		return used, changed, nil
	}
}

func (r *Refresher) nearExpiry(d Data) bool {
	return d.AccessTokenExpiresAt.Sub(r.now()) <= refreshBefore
}

func tokenKey(refreshToken string) string {
	sum := sha256.Sum256([]byte(refreshToken))
	return hex.EncodeToString(sum[:])
}

// lock chờ khóa của key với trọng số n. unlock nhả khóa; khóa không còn ai dùng thì bị xóa khỏi bộ nhớ.
func (r *Refresher) lock(ctx context.Context, key string, n int64) (unlock func(), err error) {
	r.mu.Lock()
	l := r.locks[key]
	if l == nil {
		l = &tokenLock{sem: semaphore.NewWeighted(lockExclusive)}
		r.locks[key] = l
	}
	l.users++
	r.mu.Unlock()
	leave := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if l.users--; l.users == 0 {
			delete(r.locks, key)
		}
	}
	if err := l.sem.Acquire(ctx, n); err != nil {
		leave()
		return nil, err
	}
	return func() {
		l.sem.Release(n)
		leave()
	}, nil
}

// latest lần theo kept từ d tới phiên mới nhất; ok = false khi không giữ gì cho d.
func (r *Refresher) latest(d Data) (got Data, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for {
		next := r.kept[tokenKey(d.RefreshToken)]
		if next == nil {
			return d, ok
		}
		if next.RefreshToken == d.RefreshToken {
			return *next, true
		}
		d, ok = *next, true
	}
}

// keepLatest giữ d cho key trong thời gian keep; bản ghi sau thay bản trước và có hạn riêng.
func (r *Refresher) keepLatest(key string, d Data) {
	r.mu.Lock()
	r.kept[key] = &d
	r.mu.Unlock()
	time.AfterFunc(r.keep, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.kept[key] == &d {
			delete(r.kept, key)
		}
	})
}

func (r *Refresher) refresh(ctx context.Context, refreshToken string) (Data, error) {
	resp, err := r.client.Refresh(ctx, identity.RefreshJSONRequestBody{RefreshToken: refreshToken})
	if err != nil {
		return Data{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// Đọc bỏ phần body (tối đa 64 KiB) để kết nối được dùng lại.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrain))
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return Data{}, ErrExpired
	default:
		return Data{}, fmt.Errorf("%w: identity trả %d", ErrUnavailable, resp.StatusCode)
	}
	var p identity.TokenPair
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		return Data{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return Data{
		AccessToken:          p.AccessToken,
		AccessTokenExpiresAt: p.AccessTokenExpiresAt,
		RefreshToken:         p.RefreshToken,
		SessionExpiresAt:     p.SessionExpiresAt,
	}, nil
}
