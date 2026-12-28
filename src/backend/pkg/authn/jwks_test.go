package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"minibox/pkg/apperr"
)

// fakeClock là đồng hồ giả an toàn khi gọi song song.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// jwksServer phục vụ JWKS của keys tại /.well-known/jwks.json, đếm số lần tải.
type jwksServer struct {
	*httptest.Server
	hits atomic.Int32
	fail atomic.Bool
	mu   sync.Mutex
	keys []*ecdsa.PublicKey
}

func newJWKSServer(t *testing.T, keys ...*ecdsa.PublicKey) *jwksServer {
	t.Helper()
	s := &jwksServer{keys: keys}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		s.hits.Add(1)
		if s.fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		b, err := MarshalJWKS(s.keys...)
		s.mu.Unlock()
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *jwksServer) setKeys(keys ...*ecdsa.PublicKey) { s.mu.Lock(); s.keys = keys; s.mu.Unlock() }

func remoteVerifier(srv *jwksServer, clk *fakeClock) *Verifier {
	v := NewVerifier(srv.URL, "minibox")
	v.now = clk.Now
	v.keys.(*jwksSource).now = clk.Now
	return v
}

func signAt(t *testing.T, key *ecdsa.PrivateKey, iss string, now time.Time) string {
	t.Helper()
	c := claimsAt(now)
	c["iss"] = iss
	return sign(t, key, KeyID(&key.PublicKey), c)
}

func TestJWKSUnknownKidThrottled(t *testing.T) {
	key := newKey(t)
	srv := newJWKSServer(t, &key.PublicKey)
	clk := &fakeClock{t: time.Now()}
	v := remoteVerifier(srv, clk)
	ctx := context.Background()

	if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		k := newKey(t)
		if _, err := v.Verify(ctx, signAt(t, k, srv.URL, clk.Now())); err == nil {
			t.Fatal("kid lạ phải bị từ chối")
		}
	}
	if n := srv.hits.Load(); n != 1 {
		t.Fatalf("tải JWKS %d lần trong 30 giây, muốn 1", n)
	}

	clk.Add(30 * time.Second)
	newer := newKey(t)
	srv.setKeys(&key.PublicKey, &newer.PublicKey)
	if _, err := v.Verify(ctx, signAt(t, newer, srv.URL, clk.Now())); err != nil {
		t.Fatalf("sau 30 giây kid mới phải được tải: %v", err)
	}
	for range 5 {
		k := newKey(t)
		_, _ = v.Verify(ctx, signAt(t, k, srv.URL, clk.Now()))
	}
	if n := srv.hits.Load(); n != 2 {
		t.Fatalf("tải JWKS %d lần, muốn 2", n)
	}
}

func TestJWKSUnknownKidConcurrent(t *testing.T) {
	key := newKey(t)
	srv := newJWKSServer(t, &key.PublicKey)
	clk := &fakeClock{t: time.Now()}
	v := remoteVerifier(srv, clk)
	tokens := make([]string, 20)
	for i := range tokens {
		tokens[i] = signAt(t, newKey(t), srv.URL, clk.Now())
	}
	var wg sync.WaitGroup
	for _, tok := range tokens {
		wg.Go(func() { _, _ = v.Verify(context.Background(), tok) })
	}
	wg.Wait()
	if n := srv.hits.Load(); n != 1 {
		t.Fatalf("tải JWKS %d lần, muốn 1", n)
	}
}

func TestJWKSCacheTenMinutes(t *testing.T) {
	key := newKey(t)
	srv := newJWKSServer(t, &key.PublicKey)
	clk := &fakeClock{t: time.Now()}
	v := remoteVerifier(srv, clk)
	ctx := context.Background()

	for _, step := range []time.Duration{0, 5 * time.Minute, 4*time.Minute + 59*time.Second} {
		clk.Add(step)
		if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
			t.Fatal(err)
		}
	}
	if n := srv.hits.Load(); n != 1 {
		t.Fatalf("trong 10 phút tải %d lần, muốn 1", n)
	}
	clk.Add(time.Second)
	if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
		t.Fatal(err)
	}
	if n := srv.hits.Load(); n != 2 {
		t.Fatalf("sau 10 phút tải %d lần, muốn 2", n)
	}
}

func TestJWKSStaleCacheOnError(t *testing.T) {
	key := newKey(t)
	srv := newJWKSServer(t, &key.PublicKey)
	clk := &fakeClock{t: time.Now()}
	v := remoteVerifier(srv, clk)
	ctx := context.Background()

	if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
		t.Fatal(err)
	}
	srv.fail.Store(true)
	clk.Add(59*time.Minute + 59*time.Second)
	if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
		t.Fatalf("JWKS lỗi thì phải dùng cache cũ dưới 1 giờ: %v", err)
	}
	if srv.hits.Load() != 2 {
		t.Fatalf("cache cũ phải thử tải lại, hits = %d", srv.hits.Load())
	}
	clk.Add(time.Second)
	_, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now()))
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Unavailable {
		t.Fatalf("cache quá 1 giờ phải báo Unavailable, got %v", err)
	}

	srv.fail.Store(false)
	clk.Add(30 * time.Second)
	if _, err := v.Verify(ctx, signAt(t, key, srv.URL, clk.Now())); err != nil {
		t.Fatalf("JWKS hồi phục: %v", err)
	}
}

func TestParseJWKSOnlyP256(t *testing.T) {
	key := newKey(t)
	good, err := MarshalJWKS(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Keys []map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(good, &set); err != nil {
		t.Fatal(err)
	}
	p256 := set.Keys[0]
	p384 := map[string]string{"kty": "EC", "crv": "P-384", "kid": "p384", "x": p256["x"], "y": p256["y"]}
	rsa := map[string]string{"kty": "RSA", "kid": "rsa", "n": "AQAB", "e": "AQAB"}
	offCurve := map[string]string{"kty": "EC", "crv": "P-256", "kid": "off", "x": p256["x"], "y": p256["x"]}
	set.Keys = append(set.Keys, p384, rsa, offCurve)
	b, _ := json.Marshal(set)

	keys, err := parseJWKS(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[KeyID(&key.PublicKey)] == nil || !keys[KeyID(&key.PublicKey)].Equal(&key.PublicKey) {
		t.Fatalf("keys = %v", keys)
	}
}

func TestKeyIDIsRFC7638Thumbprint(t *testing.T) {
	key := newKey(t)
	b, err := MarshalJWKS(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Keys []map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		t.Fatal(err)
	}
	k := set.Keys[0]
	canon := `{"crv":"P-256","kty":"EC","x":"` + k["x"] + `","y":"` + k["y"] + `"}`
	sum := sha256.Sum256([]byte(canon))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if KeyID(&key.PublicKey) != want || k["kid"] != want {
		t.Fatalf("kid = %q / %q, muốn %q", KeyID(&key.PublicKey), k["kid"], want)
	}
	if len(k["x"]) != 43 || len(k["y"]) != 43 {
		t.Fatalf("x, y phải đủ 32 byte: %q %q", k["x"], k["y"])
	}
	if _, ok := k["d"]; ok || k["alg"] != "ES256" || k["use"] != "sig" {
		t.Fatalf("jwk = %v", k)
	}
}
