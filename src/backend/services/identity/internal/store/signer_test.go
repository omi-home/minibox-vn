package store_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/authn"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

const issuer = "https://identity.test"

var (
	_ app.TokenIssuer = (*store.Signer)(nil)
	_ authn.KeySource = (*store.Signer)(nil)
)

func genKey(t *testing.T, c elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(c, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pkcs8PEM(t *testing.T, k *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func sec1PEM(t *testing.T, k *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
}

func publicPEM(t *testing.T, k *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func account() domain.Account {
	return *domain.NewAccount(uuid.NewV7(), domain.KindStaff, "chu@minibox.vn", "chu@minibox.vn", "Chủ", time.Now())
}

// passwordSubject là chủ thể đăng nhập chỉ bằng mật khẩu.
func passwordSubject(a domain.Account, authTime time.Time) app.TokenSubject {
	return app.TokenSubject{Account: a, AuthTime: authTime, Methods: []string{"pwd"}}
}

func newSigner(t *testing.T, priv []byte, prev []byte) *store.Signer {
	t.Helper()
	s, err := store.NewSigner(issuer, priv, prev)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func claimsOf(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token không phải JWS compact: %q", token)
	}
	var out map[string]any
	for i, p := range parts[:2] {
		b, err := base64.RawURLEncoding.DecodeString(p)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if m["alg"] != "ES256" || m["typ"] != "JWT" {
				t.Fatalf("header = %v", m)
			}
			continue
		}
		out = m
	}
	return out
}

func TestSignerIssueClaims(t *testing.T) {
	key := genKey(t, elliptic.P256())
	s := newSigner(t, pkcs8PEM(t, key), nil)
	a := account()
	authTime := time.Now().Add(-time.Minute).Truncate(time.Second)

	before := time.Now().Truncate(time.Second)
	tok, exp, err := s.Issue(passwordSubject(a, authTime))
	if err != nil {
		t.Fatal(err)
	}
	c := claimsOf(t, tok)
	iat, expC := int64(c["iat"].(float64)), int64(c["exp"].(float64))
	if expC-iat != 300 || exp.Unix() != expC || iat < before.Unix() || iat > time.Now().Unix() {
		t.Fatalf("iat=%d exp=%d trả exp=%v", iat, expC, exp)
	}
	if c["sub"] != a.ID().String() || c["kind"] != "staff" || c["iss"] != issuer ||
		int64(c["auth_time"].(float64)) != authTime.Unix() {
		t.Fatalf("claims = %v", c)
	}
	if amr, ok := c["amr"].([]any); !ok || len(amr) != 1 || amr[0] != "pwd" {
		t.Fatalf("amr = %v", c["amr"])
	}
	if perms, ok := c["perms"]; ok {
		t.Fatalf("perms = %v, muốn không có claim", perms)
	}
	if aud := c["aud"]; aud != "minibox" {
		if l, ok := aud.([]any); !ok || len(l) != 1 || l[0] != "minibox" {
			t.Fatalf("aud = %v", aud)
		}
	}
	if _, err := uuid.Parse(c["jti"].(string)); err != nil {
		t.Fatalf("jti = %v", c["jti"])
	}
	tok2, _, _ := s.Issue(passwordSubject(a, authTime))
	if claimsOf(t, tok2)["jti"] == c["jti"] {
		t.Fatal("jti phải khác nhau mỗi lần")
	}

	u, err := authn.NewVerifierWithKeys(issuer, "minibox", s).Verify(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != a.ID() || u.Kind != "staff" || !u.AuthenticatedAt.Equal(authTime) {
		t.Fatalf("user = %+v", u)
	}
}

func TestSignerIssueCarriesMethodsAndPermissions(t *testing.T) {
	s := newSigner(t, pkcs8PEM(t, genKey(t, elliptic.P256())), nil)
	subject := passwordSubject(account(), time.Now())
	subject.Methods = []string{"pwd", "mfa"}
	subject.Permissions = map[string][]string{"*": {"identity.staff.read"}, "wh:kho-hn": {"identity.audit.read"}}

	tok, _, err := s.Issue(subject)
	if err != nil {
		t.Fatal(err)
	}
	u, err := authn.NewVerifierWithKeys(issuer, "minibox", s).Verify(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(u.AuthenticationMethods, subject.Methods) {
		t.Errorf("amr = %v, muốn %v", u.AuthenticationMethods, subject.Methods)
	}
	if !reflect.DeepEqual(u.Permissions, subject.Permissions) {
		t.Errorf("perms = %v, muốn %v", u.Permissions, subject.Permissions)
	}
}

func TestSignerPreviousKeyStillVerifies(t *testing.T) {
	oldKey := genKey(t, elliptic.P256())
	other := genKey(t, elliptic.P256())
	oldTok, _, err := newSigner(t, sec1PEM(t, oldKey), nil).Issue(passwordSubject(account(), time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	prev := append(publicPEM(t, other), publicPEM(t, oldKey)...)
	cur := newSigner(t, pkcs8PEM(t, genKey(t, elliptic.P256())), prev)

	v := authn.NewVerifierWithKeys(issuer, "minibox", cur)
	if _, err := v.Verify(context.Background(), oldTok); err != nil {
		t.Fatalf("token ký bằng khóa cũ phải kiểm được: %v", err)
	}
	stranger, _, _ := newSigner(t, pkcs8PEM(t, genKey(t, elliptic.P256())), nil).Issue(passwordSubject(account(), time.Now()))
	if _, err := v.Verify(context.Background(), stranger); err == nil {
		t.Fatal("khóa lạ phải bị từ chối")
	}
}

func TestSignerJWKS(t *testing.T) {
	key := genKey(t, elliptic.P256())
	old := genKey(t, elliptic.P256())
	s := newSigner(t, pkcs8PEM(t, key), publicPEM(t, old))
	b, err := s.JWKS()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"d"`) {
		t.Fatalf("JWKS lộ khóa riêng: %s", b)
	}
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		t.Fatal(err)
	}
	if len(set.Keys) != 2 || set.Keys[0]["kid"] != authn.KeyID(&key.PublicKey) || set.Keys[1]["kid"] != authn.KeyID(&old.PublicKey) {
		t.Fatalf("JWKS = %s", b)
	}
	for _, k := range set.Keys {
		if _, ok := k["d"]; ok {
			t.Fatalf("JWKS có trường d: %v", k)
		}
	}
	tok, _, _ := s.Issue(passwordSubject(account(), time.Now()))
	h, _ := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[0])
	if !strings.Contains(string(h), `"kid":"`+authn.KeyID(&key.PublicKey)+`"`) {
		t.Fatalf("header = %s", h)
	}
}

func TestSignerRejectsBadKeys(t *testing.T) {
	good := pkcs8PEM(t, genKey(t, elliptic.P256()))
	p384 := genKey(t, elliptic.P384())
	cases := map[string]struct{ priv, prev []byte }{
		"khóa riêng P-384":  {pkcs8PEM(t, p384), nil},
		"khóa riêng rỗng":   {nil, nil},
		"khóa riêng rác":    {[]byte("-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n"), nil},
		"khóa cũ P-384":     {good, publicPEM(t, p384)},
		"khóa cũ không PEM": {good, []byte("abc")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.NewSigner(issuer, tc.priv, tc.prev); err == nil {
				t.Fatal("phải lỗi")
			}
		})
	}
	if _, err := store.NewSigner(issuer, good, []byte("  \n")); err != nil {
		t.Fatalf("danh sách khóa cũ rỗng phải được nhận: %v", err)
	}
}
