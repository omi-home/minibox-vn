package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
)

const testIssuer = "https://identity.test"

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// staticKeys là KeySource cố định cho test.
type staticKeys map[string]*ecdsa.PublicKey

func (s staticKeys) PublicKey(_ context.Context, kid string) (*ecdsa.PublicKey, error) {
	if k, ok := s[kid]; ok {
		return k, nil
	}
	return nil, errors.New("kid lạ")
}

// fakeClock là đồng hồ giả an toàn khi gọi song song.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func claimsAt(now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss":       testIssuer,
		"aud":       []string{"minibox"},
		"sub":       uuid.NewV7().String(),
		"kind":      "staff",
		"auth_time": now.Unix(),
		"amr":       []string{"pwd"},
		"jti":       uuid.NewV4().String(),
		"iat":       now.Unix(),
		"exp":       now.Add(5 * time.Minute).Unix(),
	}
}

func sign(t *testing.T, key *ecdsa.PrivateKey, kid string, c jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, c)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerifyValidToken(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})
	now := time.Now()
	c := claimsAt(now.Add(-time.Minute))
	c["auth_time"] = now.Add(-2 * time.Minute).Unix()

	u, err := v.Verify(context.Background(), sign(t, key, kid, c))
	if err != nil {
		t.Fatal(err)
	}
	if u.ID.String() != c["sub"] || u.Kind != "staff" || u.AuthenticatedAt.Unix() != now.Add(-2*time.Minute).Unix() ||
		len(u.AuthenticationMethods) != 1 || u.AuthenticationMethods[0] != "pwd" {
		t.Fatalf("user = %+v", u)
	}
}

func TestVerifyRejects(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})
	now := time.Now()
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vP384 := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{"k384": &p384.PublicKey})

	with := func(k string, val any) string {
		c := claimsAt(now)
		if val == nil {
			delete(c, k)
		} else {
			c[k] = val
		}
		return sign(t, key, kid, c)
	}
	none := func() string {
		tok := jwt.NewWithClaims(jwt.SigningMethodNone, claimsAt(now))
		tok.Header["kid"] = kid
		s, err := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}()
	hs := func() string {
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claimsAt(now))
		tok.Header["kid"] = kid
		s, err := tok.SignedString(pubDER)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}()
	es384 := func() string {
		tok := jwt.NewWithClaims(jwt.SigningMethodES384, claimsAt(now))
		tok.Header["kid"] = "k384"
		s, err := tok.SignedString(p384)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}()
	other := newKey(t)

	cases := []struct {
		name  string
		v     *Verifier
		token string
	}{
		{"alg none", v, none},
		{"HS256 ký bằng public key", v, hs},
		{"sai iss", v, with("iss", "https://evil.test")},
		{"sai aud", v, with("aud", []string{"other"})},
		{"hết hạn 10 giây trước", v, with("exp", now.Add(-10*time.Second).Unix())},
		{"thiếu exp", v, with("exp", nil)},
		{"kid lạ", v, sign(t, other, KeyID(&other.PublicKey), claimsAt(now))},
		{"sai chữ ký", v, sign(t, other, kid, claimsAt(now))},
		{"sub không phải uuid", v, with("sub", "abc")},
		{"thiếu kind", v, with("kind", nil)},
		{"thiếu auth_time", v, with("auth_time", nil)},
		{"khóa P-384", vP384, es384},
		{"rác", v, "abc.def.ghi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if u, err := tc.v.Verify(context.Background(), tc.token); err == nil {
				t.Fatalf("phải từ chối, got %+v", u)
			}
		})
	}
}

func TestVerifyClockSkew(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})
	now := time.Now()
	v.now = func() time.Time { return now }

	cases := []struct {
		name   string
		issued time.Time
		ok     bool
	}{
		{"iat sớm hơn 2 giây", now.Add(2 * time.Second), true},
		{"iat sớm hơn 10 giây", now.Add(10 * time.Second), false},
		{"hết hạn 3 giây trước", now.Add(-5*time.Minute - 3*time.Second), true},
		{"hết hạn 10 giây trước", now.Add(-5*time.Minute - 10*time.Second), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.Verify(context.Background(), sign(t, key, kid, claimsAt(tc.issued)))
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, muốn ok = %v", err, tc.ok)
			}
		})
	}
}

func TestMiddleware(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})
	var seen currentuser.User
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = currentuser.From(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	c := claimsAt(time.Now())

	for name, auth := range map[string]string{
		"thiếu header": "",
		"không Bearer": "Basic abc",
		"token sai":    "Bearer abc.def.ghi",
		"Bearer rỗng":  "Bearer ",
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/me", nil)
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnauthorized || rec.Header().Get("Content-Type") != "application/problem+json" ||
				!strings.Contains(rec.Body.String(), `"code":"unauthorized"`) {
				t.Fatalf("got %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
			}
		})
	}

	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/me", nil)
	r.Header.Set("Authorization", "Bearer "+sign(t, key, kid, c))
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNoContent || seen.ID.String() != c["sub"] {
		t.Fatalf("got %d, user %+v", rec.Code, seen)
	}
}

func TestMiddlewareKeysUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	key := newKey(t)
	v := NewVerifier(srv.URL, "minibox")
	h := v.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	c := claimsAt(time.Now())
	c["iss"] = srv.URL
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/me", nil)
	r.Header.Set("Authorization", "Bearer "+sign(t, key, KeyID(&key.PublicKey), c))
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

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
