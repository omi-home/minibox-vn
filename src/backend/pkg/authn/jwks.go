package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"minibox/pkg/apperr"
)

const (
	// jwksFresh là thời gian dùng JWKS đã tải mà không tải lại.
	jwksFresh = 10 * time.Minute
	// jwksMinInterval là khoảng cách tối thiểu giữa hai lần tải, kể cả khi gặp kid lạ.
	jwksMinInterval = 30 * time.Second
	// jwksMaxStale là tuổi tối đa của JWKS còn được dùng khi tải lại lỗi.
	jwksMaxStale = time.Hour
	// jwksMaxBytes giới hạn kích thước body JWKS.
	jwksMaxBytes = 64 << 10
)

// jwk là một public key EC P-256 dạng JWK (RFC 7517).
type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	Kid string `json:"kid,omitempty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
}

type jwkSet struct {
	Keys []jwk `json:"keys"`
}

// coords trả x, y của khóa P-256 dạng base64url, mỗi số đủ 32 byte; ok = false khi khóa không phải P-256 hợp lệ.
func coords(pub *ecdsa.PublicKey) (x, y string, ok bool) {
	if pub == nil || pub.Curve != elliptic.P256() {
		return "", "", false
	}
	b, err := pub.Bytes() // 0x04 || x || y
	if err != nil {
		return "", "", false
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc(b[1:33]), enc(b[33:]), true
}

// KeyID trả thumbprint RFC 7638 (SHA-256, base64url) của khóa P-256, dùng làm kid;
// trả chuỗi rỗng khi khóa không phải P-256 hợp lệ.
func KeyID(pub *ecdsa.PublicKey) string {
	x, y, ok := coords(pub)
	if !ok {
		return ""
	}
	sum := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + x + `","y":"` + y + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// MarshalJWKS trả JWKS chỉ chứa phần công khai của các khóa P-256, giữ thứ tự.
func MarshalJWKS(keys ...*ecdsa.PublicKey) ([]byte, error) {
	set := jwkSet{Keys: make([]jwk, 0, len(keys))}
	for _, k := range keys {
		x, y, ok := coords(k)
		if !ok {
			return nil, errors.New("authn: chỉ nhận khóa P-256")
		}
		set.Keys = append(set.Keys, jwk{Kty: "EC", Crv: "P-256", X: x, Y: y, Kid: KeyID(k), Use: "sig", Alg: "ES256"})
	}
	return json.Marshal(set)
}

// parseJWKS đọc JWKS và trả các khóa EC P-256 hợp lệ theo kid tính lại; khóa khác bị bỏ qua.
func parseJWKS(b []byte) (map[string]*ecdsa.PublicKey, error) {
	var set jwkSet
	if err := json.Unmarshal(b, &set); err != nil {
		return nil, fmt.Errorf("authn: JWKS hỏng: %w", err)
	}
	keys := make(map[string]*ecdsa.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kty != "EC" || k.Crv != "P-256" || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != "ES256") {
			continue
		}
		x, errX := base64.RawURLEncoding.DecodeString(k.X)
		y, errY := base64.RawURLEncoding.DecodeString(k.Y)
		if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			continue
		}
		// ParseUncompressedPublicKey từ chối điểm không nằm trên đường cong.
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		if err != nil {
			continue
		}
		keys[KeyID(pub)] = pub
	}
	return keys, nil
}

// jwksSource tải JWKS qua HTTP: giữ 10 phút, tải lại khi gặp kid lạ nhưng không
// quá một lần mỗi 30 giây, và dùng bản cũ tối đa 1 giờ khi tải lỗi.
type jwksSource struct {
	url    string
	client *http.Client
	now    func() time.Time
	group  singleflight.Group

	mu          sync.Mutex
	keys        map[string]*ecdsa.PublicKey
	fetchedAt   time.Time // lần tải thành công gần nhất
	attemptedAt time.Time // lần thử tải gần nhất
}

func newJWKSSource(url string) *jwksSource {
	return &jwksSource{url: url, client: &http.Client{Timeout: 5 * time.Second}, now: time.Now}
}

var errKeysUnavailable = apperr.New(apperr.Unavailable, "auth_unavailable", "Không lấy được khóa kiểm token.")

// PublicKey cài KeySource.
func (s *jwksSource) PublicKey(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	s.mu.Lock()
	now := s.now()
	_, found := s.keys[kid]
	fresh := !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < jwksFresh
	mayFetch := s.attemptedAt.IsZero() || now.Sub(s.attemptedAt) >= jwksMinInterval
	s.mu.Unlock()

	if (!fresh || !found) && mayFetch {
		// Lỗi tải không trả ngay: bản cũ còn dùng được thì dùng.
		if _, err, _ := s.group.Do("", func() (any, error) { return nil, s.refresh(ctx) }); err != nil {
			slog.WarnContext(ctx, "authn: tải JWKS lỗi", "url", s.url, "err", err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetchedAt.IsZero() || s.now().Sub(s.fetchedAt) >= jwksMaxStale {
		return nil, errKeysUnavailable
	}
	k, found := s.keys[kid]
	if !found {
		return nil, fmt.Errorf("authn: kid lạ %q", kid)
	}
	return k, nil
}

// refresh tải JWKS, trừ khi lần thử gần nhất chưa quá 30 giây.
func (s *jwksSource) refresh(ctx context.Context) error {
	s.mu.Lock()
	now := s.now()
	if !s.attemptedAt.IsZero() && now.Sub(s.attemptedAt) < jwksMinInterval {
		s.mu.Unlock()
		return nil
	}
	s.attemptedAt = now
	s.mu.Unlock()

	keys, err := s.fetch(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.keys, s.fetchedAt = keys, now
	s.mu.Unlock()
	return nil
}

func (s *jwksSource) fetch(ctx context.Context) (map[string]*ecdsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("authn: tải JWKS trả %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes))
	if err != nil {
		return nil, err
	}
	return parseJWKS(b)
}
