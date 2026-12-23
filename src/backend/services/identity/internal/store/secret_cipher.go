package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"

	"uuid"
)

// ErrSecretCipherKeySize báo khóa mã hóa secret không đúng 32 byte.
var ErrSecretCipherKeySize = errors.New("store: khóa mã hóa secret phải đúng 32 byte")

// ErrSecretCipherSealed báo bản mã hóa secret hỏng hoặc bị sửa.
var ErrSecretCipherSealed = errors.New("store: bản mã hóa secret hỏng hoặc bị sửa")

// SecretCipher mã hóa secret TOTP bằng AES-256-GCM với AAD là id tài khoản.
type SecretCipher struct {
	gcm cipher.AEAD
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
	return &SecretCipher{gcm: gcm}, nil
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
