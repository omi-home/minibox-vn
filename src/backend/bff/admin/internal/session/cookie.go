// Package session mã hóa phiên đăng nhập của BFF admin vào một cookie duy nhất.
package session

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	cookieName    = "__Host-minibox_admin"
	keySize       = 32
	maxCookieSize = 4096
)

// Data là nội dung phiên được giữ trong cookie.
type Data struct {
	AccessToken          string    `json:"at"`
	AccessTokenExpiresAt time.Time `json:"ate"`
	RefreshToken         string    `json:"rt"`
	SessionExpiresAt     time.Time `json:"se"`
}

// Codec mã hóa và giải mã cookie phiên bằng AES-256-GCM.
type Codec struct {
	aead cipher.AEAD
}

// NewCodec tạo Codec từ khóa đúng 32 byte.
func NewCodec(key []byte) (*Codec, error) {
	if len(key) != keySize {
		return nil, errors.New("session: khóa phải đúng 32 byte")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Codec{aead: aead}, nil
}

// Read giải mã cookie phiên của request; trả false khi thiếu, bị sửa hoặc sai khóa.
func (c *Codec) Read(r *http.Request) (Data, bool) {
	ck, err := r.Cookie(cookieName)
	if err != nil {
		return Data{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(ck.Value)
	ns := c.aead.NonceSize()
	if err != nil || len(raw) < ns+c.aead.Overhead() {
		return Data{}, false
	}
	sealed, err := c.aead.Open(nil, raw[:ns], raw[ns:], []byte(cookieName))
	if err != nil {
		return Data{}, false
	}
	plain, err := io.ReadAll(flate.NewReader(bytes.NewReader(sealed)))
	if err != nil {
		return Data{}, false
	}
	var d Data
	if json.Unmarshal(plain, &d) != nil {
		return Data{}, false
	}
	return d, true
}

// Write mã hóa d và đặt cookie phiên, hết hạn đúng lúc SessionExpiresAt.
func (c *Codec) Write(w http.ResponseWriter, d Data) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return err
	}
	if _, err := fw.Write(raw); err != nil {
		return err
	}
	if err := fw.Close(); err != nil {
		return err
	}
	plain := buf.Bytes()
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := c.aead.Seal(nonce, nonce, plain, []byte(cookieName))
	ck := &http.Cookie{
		Name:     cookieName,
		Value:    base64.RawURLEncoding.EncodeToString(sealed),
		Path:     "/",
		Expires:  d.SessionExpiresAt,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
	if len(ck.String()) >= maxCookieSize {
		return errors.New("session: cookie vượt 4096 byte")
	}
	http.SetCookie(w, ck)
	return nil
}

// Clear xóa cookie phiên khỏi trình duyệt.
func (c *Codec) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
