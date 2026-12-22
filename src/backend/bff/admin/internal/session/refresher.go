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

	"golang.org/x/sync/singleflight"

	"minibox/bff/admin/internal/clients/identity"
)

const (
	refreshBefore  = 30 * time.Second
	refreshTimeout = 5 * time.Second
	refreshKeep    = 30 * time.Second
	maxDrain       = 64 << 10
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

	mu   sync.Mutex
	kept map[string]Data // SHA-256 của refresh token cũ → phiên mới
}

// NewRefresher tạo Refresher gọi identity qua client và lấy giờ hiện tại từ now.
func NewRefresher(client identity.ClientInterface, now func() time.Time) *Refresher {
	return &Refresher{
		client:  client,
		now:     now,
		timeout: refreshTimeout,
		keep:    refreshKeep,
		kept:    map[string]Data{},
	}
}

// Ensure trả d nguyên vẹn khi access token còn trên 30 giây; nếu không, trả phiên đã làm mới với changed = true.
// Các lần gọi cùng refresh token trong lúc đang làm mới hoặc trong 30 giây sau đó nhận chung một kết quả.
// Giới hạn: nếu identity đã xoay token mà phản hồi bị mất (timeout, lỗi mạng), lần sau dùng lại token cũ bị thu hồi và người dùng phải đăng nhập lại.
func (r *Refresher) Ensure(ctx context.Context, d Data) (fresh Data, changed bool, err error) {
	if d.AccessTokenExpiresAt.Sub(r.now()) > refreshBefore {
		return d, false, nil
	}
	sum := sha256.Sum256([]byte(d.RefreshToken))
	key := hex.EncodeToString(sum[:])

	ch := r.group.DoChan(key, func() (any, error) {
		r.mu.Lock()
		got, ok := r.kept[key]
		r.mu.Unlock()
		if ok {
			return got, nil
		}
		// Context riêng: một người gọi bị hủy không được làm hỏng lần làm mới chung.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
		defer cancel()
		got, err := r.refresh(cctx, d.RefreshToken)
		if err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.kept[key] = got
		r.mu.Unlock()
		time.AfterFunc(r.keep, func() {
			r.mu.Lock()
			delete(r.kept, key)
			r.mu.Unlock()
		})
		return got, nil
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return Data{}, false, res.Err
		}
		return res.Val.(Data), true, nil
	case <-ctx.Done():
		return Data{}, false, ctx.Err()
	}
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
