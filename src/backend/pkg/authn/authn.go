// Package authn kiểm access token ES256 và gắn người dùng vào context.
package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/pkg/httpx"
)

// KeySource tìm public key kiểm chữ ký theo kid.
type KeySource interface {
	// PublicKey trả public key của kid, hoặc lỗi khi không có.
	// Lỗi apperr.Unavailable báo không lấy được danh sách khóa.
	PublicKey(ctx context.Context, kid string) (*ecdsa.PublicKey, error)
}

// Claims là phần thân của access token.
type Claims struct {
	jwt.RegisteredClaims
	// Kind là loại tài khoản.
	Kind string `json:"kind"`
	// AuthTime là lần xác thực gần nhất.
	AuthTime *jwt.NumericDate `json:"auth_time"`
	// AMR là các cách đã dùng để xác thực.
	AMR []string `json:"amr"`
	// Permissions là các mã quyền theo phạm vi: "*", "farm:<mã>" hoặc "wh:<mã>".
	Permissions map[string][]string `json:"perms,omitempty"`
}

// Verifier kiểm access token theo issuer, audience và khóa từ KeySource.
type Verifier struct {
	issuer   string
	audience string
	keys     KeySource
	now      func() time.Time
}

// NewVerifier tạo Verifier lấy khóa từ <issuer>/.well-known/jwks.json.
func NewVerifier(issuer, audience string) *Verifier {
	url := strings.TrimSuffix(issuer, "/") + "/.well-known/jwks.json"
	return NewVerifierWithKeys(issuer, audience, newJWKSSource(url))
}

// NewVerifierWithKeys tạo Verifier lấy khóa từ keys.
func NewVerifierWithKeys(issuer, audience string, keys KeySource) *Verifier {
	return &Verifier{issuer: issuer, audience: audience, keys: keys, now: time.Now}
}

// clockSkew là độ lệch đồng hồ cho phép giữa máy ký và máy kiểm.
const clockSkew = 5 * time.Second

var errUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")

// Verify kiểm token và trả người dùng trong đó. Token sai trả apperr.Unauthorized;
// không lấy được khóa trả apperr.Unavailable.
func (v *Verifier) Verify(ctx context.Context, token string) (currentuser.User, error) {
	var c Claims
	_, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("thiếu kid")
		}
		k, err := v.keys.PublicKey(ctx, kid)
		if err != nil {
			return nil, err
		}
		if k.Curve != elliptic.P256() {
			return nil, errors.New("khóa không phải P-256")
		}
		return k, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(v.now),
		jwt.WithLeeway(clockSkew),
	)
	if err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Kind == apperr.Unavailable {
			return currentuser.User{}, ae
		}
		return currentuser.User{}, errUnauthorized
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil || c.Kind == "" || c.AuthTime == nil {
		return currentuser.User{}, errUnauthorized
	}
	return currentuser.User{
		ID:                    id,
		Kind:                  c.Kind,
		AuthenticatedAt:       c.AuthTime.Time,
		AuthenticationMethods: c.AMR,
		Permissions:           c.Permissions,
	}, nil
}

// Middleware đòi header "Authorization: Bearer <token>" hợp lệ và gắn người dùng
// vào context bằng currentuser.With; ngược lại trả lỗi RFC 9457 (401, hoặc 503 khi không lấy được khóa).
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Tên scheme không phân biệt hoa thường (RFC 9110 §11.1).
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			httpx.WriteProblem(w, r, errUnauthorized)
			return
		}
		u, err := v.Verify(r.Context(), token)
		if err != nil {
			httpx.WriteProblem(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(currentuser.With(r.Context(), u)))
	})
}
