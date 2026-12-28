package store

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"uuid"

	"minibox/pkg/authn"
	"minibox/services/identity/internal/app"
)

// Audience là aud của access token.
const Audience = "minibox"

// accessTokenTTL là thời hạn của access token.
const accessTokenTTL = 5 * time.Minute

// Signer ký access token ES256 bằng khóa hiện hành và công bố khóa hiện hành
// cùng các khóa cũ để kiểm token ký trước lần xoay khóa.
type Signer struct {
	issuer string
	key    *ecdsa.PrivateKey
	kid    string
	keys   map[string]*ecdsa.PublicKey
	order  []*ecdsa.PublicKey
}

// NewSigner tạo Signer từ khóa riêng P-256 dạng PEM (PKCS#8 hoặc SEC 1) và
// các public key cũ dạng PEM (PKIX) nối liền nhau, có thể rỗng.
func NewSigner(issuer string, privatePEM, previousPublicPEMs []byte) (*Signer, error) {
	key, err := parsePrivateKey(privatePEM)
	if err != nil {
		return nil, err
	}
	s := &Signer{issuer: issuer, key: key, kid: authn.KeyID(&key.PublicKey), keys: map[string]*ecdsa.PublicKey{}}
	s.add(&key.PublicKey)
	rest := previousPublicPEMs
	for len(strings.TrimSpace(string(rest))) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "PUBLIC KEY" {
			return nil, errors.New("store: khóa cũ phải là PEM PUBLIC KEY")
		}
		k, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("store: khóa cũ hỏng: %w", err)
		}
		pub, ok := k.(*ecdsa.PublicKey)
		if !ok || pub.Curve != elliptic.P256() {
			return nil, errors.New("store: khóa cũ phải là EC P-256")
		}
		s.add(pub)
	}
	return s, nil
}

func parsePrivateKey(b []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("store: khóa ký phải là PEM")
	}
	var key any
	var err error
	switch block.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("store: khóa ký có kiểu PEM %q không hỗ trợ", block.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("store: khóa ký hỏng: %w", err)
	}
	k, ok := key.(*ecdsa.PrivateKey)
	if !ok || k.Curve != elliptic.P256() {
		return nil, errors.New("store: khóa ký phải là EC P-256")
	}
	return k, nil
}

func (s *Signer) add(pub *ecdsa.PublicKey) {
	kid := authn.KeyID(pub)
	if _, dup := s.keys[kid]; dup {
		return
	}
	s.keys[kid] = pub
	s.order = append(s.order, pub)
}

// Issue cấp access token 5 phút cho subject; subject không có quyền thì token không có claim perms.
func (s *Signer) Issue(subject app.TokenSubject) (string, time.Time, error) {
	now := time.Now().Truncate(time.Second)
	exp := now.Add(accessTokenTTL)
	c := authn.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Subject:   subject.Account.ID().String(),
			Audience:  jwt.ClaimStrings{Audience},
			ExpiresAt: jwt.NewNumericDate(exp),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        uuid.NewV4().String(),
		},
		Kind:        string(subject.Account.Kind()),
		AuthTime:    jwt.NewNumericDate(subject.AuthTime),
		AMR:         subject.Methods,
		Permissions: subject.Permissions,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, c)
	tok.Header["kid"] = s.kid
	signed, err := tok.SignedString(s.key)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("store: ký access token: %w", err)
	}
	return signed, exp, nil
}

// PublicKey trả public key hiện hành hoặc cũ theo kid.
func (s *Signer) PublicKey(_ context.Context, kid string) (*ecdsa.PublicKey, error) {
	if k, ok := s.keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("store: kid lạ %q", kid)
}

// JWKS trả JWKS gồm khóa hiện hành rồi các khóa cũ, chỉ phần công khai.
func (s *Signer) JWKS() ([]byte, error) {
	return authn.MarshalJWKS(s.order...)
}
