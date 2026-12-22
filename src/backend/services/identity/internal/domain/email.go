// Package domain chứa quy tắc thuần của miền identity.
package domain

import (
	"net/mail"
	"strings"

	"minibox/pkg/apperr"
)

// NormalizeEmail chuẩn hóa địa chỉ email: bỏ khoảng trắng hai đầu và chuyển chữ thường toàn bộ.
func NormalizeEmail(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return "", apperr.New(apperr.Validation, "email_invalid", "Địa chỉ email không hợp lệ.")
	}
	if len(s) > 254 {
		return "", apperr.New(apperr.Validation, "email_invalid", "Địa chỉ email không hợp lệ.")
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 || !validEmailParts(s[:at], s[at+1:]) {
		return "", apperr.New(apperr.Validation, "email_invalid", "Địa chỉ email không hợp lệ.")
	}
	return s, nil
}

func validEmailParts(local, dom string) bool {
	if len(local) == 0 || len(local) > 64 || len(dom) == 0 || len(dom) > 253 {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") || strings.HasPrefix(dom, "-") ||
		strings.HasSuffix(dom, "-") || strings.Contains(dom, "..") {
		return false
	}
	for _, r := range local {
		if r > 127 || !isAtomChar(r) {
			return false
		}
	}
	for _, r := range dom {
		if r > 127 || !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	if !strings.Contains(dom, ".") {
		return false
	}
	last := dom[strings.LastIndexByte(dom, '.')+1:]
	if len(last) < 2 {
		return false
	}
	for _, r := range last {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func isAtomChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		return true
	}
	switch r {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '/', '=', '?', '^', '_', '`', '{', '|', '}', '~', '.':
		return true
	}
	return false
}
