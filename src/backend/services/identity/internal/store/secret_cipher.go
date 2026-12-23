package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"

	"uuid"
)

// ErrSecretCipherKeySize báo khóa mã hóa secret không đúng 32 byte.
var ErrSecretCipherKeySize = errors.New("store: khóa mã hóa secret phải đúng 32 byte")

// ErrSecretCipherSealed báo bản mã hóa secret hỏng hoặc bị sửa.
var ErrSecretCipherSealed = errors.New("store: bản mã hóa secret hỏng hoặc bị sửa")

// digestInfo là context info khi dẫn khóa con cho Digest từ khóa gốc; lộ khóa con
// không làm lộ khóa AES (khóa AES là khóa gốc, người có khóa gốc vẫn dẫn được khóa con).
const digestInfo = "minibox recovery code"

// SecretCipher mã hóa secret TOTP bằng AES-256-GCM với AAD là id tài khoản, và băm
// có khóa mã khôi phục bằng HMAC-SHA-256 với khóa con HKDF riêng.
type SecretCipher struct {
	gcm       cipher.AEAD
	digestKey []byte
}

// NewSecretCipher tạo SecretCipher từ khóa 32 byte; khóa khác 32 byte trả ErrSecretCipherKeySize.
func NewSecretCipher(key []byte) (*SecretCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("%w: khóa dài %d byte", ErrSecretCipherKeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: tạo bộ mã hóa secret: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("store: tạo bộ mã hóa secret: %w", err)
	}
	digestKey, err := hkdf.Key(sha256.New, key, nil, digestInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("store: dẫn khóa con cho mã khôi phục: %w", err)
	}
	return &SecretCipher{gcm: gcm, digestKey: digestKey}, nil
}

// Seal mã hóa plain bằng nonce ngẫu nhiên đặt ở đầu, AAD là id tài khoản dạng nhị phân.
func (c *SecretCipher) Seal(plain []byte, accountID uuid.UUID) []byte {
	nonce := make([]byte, c.gcm.NonceSize())
	_, _ = rand.Read(nonce) // crypto/rand.Read không bao giờ trả lỗi
	sealed := c.gcm.Seal(nonce, nonce, plain, accountID[:])
	return sealed
}

// Open giải mã sealed của accountID; bản hỏng, bị sửa hoặc sai accountID trả ErrSecretCipherSealed.
func (c *SecretCipher) Open(sealed []byte, accountID uuid.UUID) ([]byte, error) {
	nonceSize := c.gcm.NonceSize()
	if len(sealed) < nonceSize {
		return nil, ErrSecretCipherSealed
	}
	plain, err := c.gcm.Open(nil, sealed[:nonceSize], sealed[nonceSize:], accountID[:])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSecretCipherSealed, err)
	}
	return plain, nil
}

// Digest trả băm có khóa 32 byte của value gắn với accountID: HMAC-SHA-256 bằng khóa con
// riêng (HKDF từ khóa gốc, info digestInfo) trên accountID nối value. Cùng khóa, value và
// accountID cho cùng kết quả, đổi một trong ba cho kết quả khác; không khóa thì dò được
// vì value (mã khôi phục) chỉ có entropy thấp. Không dùng thẳng khóa AES.
func (c *SecretCipher) Digest(value []byte, accountID uuid.UUID) []byte {
	mac := hmac.New(sha256.New, c.digestKey)
	mac.Write(accountID[:])
	mac.Write(value)
	return mac.Sum(nil)
}
