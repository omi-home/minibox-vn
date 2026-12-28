package domain

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

// Tham số TOTP theo RFC 6238; khớp mặc định của các ứng dụng xác thực.
const (
	totpSecretSize = 20
	totpPeriod     = 30 // giây
	totpSkew       = 1  // số bước lệch được nhận về mỗi phía
)

// NewTOTPSecret sinh secret TOTP ngẫu nhiên 20 byte.
func NewTOTPSecret() []byte {
	secret := make([]byte, totpSecretSize)
	_, _ = rand.Read(secret) // crypto/rand.Read không bao giờ trả lỗi
	return secret
}

// TOTPCode tính mã 6 chữ số của secret tại bước thời gian step.
func TOTPCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}

// MatchTOTP tìm bước mà code khớp trong khoảng lệch một bước quanh now.
// Bước không lớn hơn lastStep bị từ chối để mỗi mã chỉ dùng một lần;
// bên gọi phải lưu step trả về làm lastStep cho lần sau.
func MatchTOTP(secret []byte, code string, now time.Time, lastStep *int64) (step int64, ok bool) {
	current := now.Unix() / totpPeriod
	// Không thoát sớm để thời gian chạy không lộ bước nào khớp. Hai bước trùng
	// mã thì lấy bước lớn hơn, nên mã đó không dùng lại được.
	for candidate := current - totpSkew; candidate <= current+totpSkew; candidate++ {
		matched := subtle.ConstantTimeCompare([]byte(TOTPCode(secret, candidate)), []byte(code)) == 1
		if matched && (lastStep == nil || candidate > *lastStep) {
			step, ok = candidate, true
		}
	}
	return step, ok
}

// TOTPURI dựng URI otpauth để ứng dụng xác thực đăng ký secret qua mã QR.
func TOTPURI(secret []byte, email string) string {
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	return "otpauth://totp/Minibox:" + url.PathEscape(email) + "?secret=" + encoded + "&issuer=Minibox"
}
