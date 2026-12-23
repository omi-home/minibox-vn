package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"uuid"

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

func TestVerifyPermissions(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})
	c := claimsAt(time.Now())
	c["perms"] = map[string][]string{"*": {"identity.staff.read"}, "wh:kho-hn": {"x.y.z"}}

	u, err := v.Verify(context.Background(), sign(t, key, kid, c))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"*": {"identity.staff.read"}, "wh:kho-hn": {"x.y.z"}}
	if !reflect.DeepEqual(u.Permissions, want) {
		t.Fatalf("Permissions = %v, muốn %v", u.Permissions, want)
	}
}

func TestVerifyWithoutPermissions(t *testing.T) {
	key := newKey(t)
	kid := KeyID(&key.PublicKey)
	v := NewVerifierWithKeys(testIssuer, "minibox", staticKeys{kid: &key.PublicKey})

	u, err := v.Verify(context.Background(), sign(t, key, kid, claimsAt(time.Now())))
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Permissions) != 0 {
		t.Fatalf("Permissions = %v, muốn rỗng", u.Permissions)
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
		{"iat muộn hơn 2 giây", now.Add(2 * time.Second), true},
		{"iat muộn hơn 10 giây", now.Add(10 * time.Second), false},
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

	token := sign(t, key, kid, c)
	for _, scheme := range []string{"Bearer", "bearer", "BEARER"} {
		t.Run(scheme, func(t *testing.T) {
			seen = currentuser.User{}
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/me", nil)
			r.Header.Set("Authorization", scheme+" "+token)
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusNoContent || seen.ID.String() != c["sub"] {
				t.Fatalf("got %d, user %+v", rec.Code, seen)
			}
		})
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
