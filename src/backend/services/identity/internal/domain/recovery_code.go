package domain

import (
	"crypto/rand"
	"strings"
	"unicode"
)

// recoveryAlphabet có 32 ký tự, bỏ 0, 1, I, O để tránh nhầm lẫn khi đọc. 256 chia hết cho 32 nên lấy byte & 31 không lệch phân bố.
const recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// recoveryCodeLen là số ký tự của một mã, không tính dấu gạch giữa.
const recoveryCodeLen = 8

// recoveryCodeCount là số mã khôi phục cấp cho một tài khoản.
const recoveryCodeCount = 10

// NewRecoveryCodes sinh 10 mã khôi phục dạng XXXX-XXXX: plain gửi cho người dùng, hashes là HashSecret của từng mã đã chuẩn hóa để lưu.
func NewRecoveryCodes() (plain []string, hashes [][]byte) {
	plain = make([]string, recoveryCodeCount)
	hashes = make([][]byte, recoveryCodeCount)
	buf := make([]byte, recoveryCodeLen)
	for i := range plain {
		rand.Read(buf) // từ Go 1.24 rand.Read không trả lỗi.
		var sb strings.Builder
		for j, b := range buf {
			if j == recoveryCodeLen/2 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[b&31])
		}
		plain[i] = sb.String()
		hashes[i] = HashSecret(plain[i])
	}
	return plain, hashes
}

// NormalizeRecoveryCode đưa mã người dùng nhập về dạng XXXX-XXXX in hoa; bỏ khoảng trắng và gạch ngang, trả false nếu không đủ 8 ký tự thuộc bảng mã.
func NormalizeRecoveryCode(raw string) (string, bool) {
	var sb strings.Builder
	for _, r := range strings.ToUpper(raw) {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return "", false
		}
		sb.WriteRune(r)
	}
	s := sb.String()
	if len(s) != recoveryCodeLen {
		return "", false
	}
	return s[:recoveryCodeLen/2] + "-" + s[recoveryCodeLen/2:], true
}
