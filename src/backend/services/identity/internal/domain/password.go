package domain

import (
	_ "embed"
	"strings"
	"sync"
	"unicode/utf8"

	"minibox/pkg/apperr"
)

//go:embed common_passwords.txt
var commonPasswordsText string

var (
	commonOnce      sync.Once
	commonPasswords map[string]struct{}
)

// CheckPassword kiểm tra mật khẩu: 10–128 rune và không nằm trong danh sách mật khẩu phổ biến.
func CheckPassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < 10 {
		return apperr.New(apperr.Validation, "password_too_short", "Mật khẩu quá ngắn.")
	}
	if n > 128 {
		return apperr.New(apperr.Validation, "password_too_long", "Mật khẩu quá dài.")
	}
	commonOnce.Do(func() {
		commonPasswords = make(map[string]struct{}, 122200)
		for _, line := range strings.Split(commonPasswordsText, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			commonPasswords[strings.ToLower(line)] = struct{}{}
		}
	})
	if _, ok := commonPasswords[strings.ToLower(password)]; ok {
		return apperr.New(apperr.Validation, "password_too_common", "Mật khẩu quá phổ biến.")
	}
	return nil
}

// CommonPasswordsForTest trả về danh sách mật khẩu phổ biến đã nhúng, bỏ qua dòng chú thích.
func CommonPasswordsForTest() []string {
	var out []string
	for _, line := range strings.Split(commonPasswordsText, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}
