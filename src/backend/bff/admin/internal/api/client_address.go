package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientAddress tách địa chỉ IP của khách từ request: lấy phần tử cuối
// của X-Forwarded-For; thiếu header thì lấy IP của RemoteAddr. Giá trị
// không phải IP hợp lệ thì trả rỗng và identity bỏ qua giới hạn theo địa chỉ.
//
// shortcut: Next không thêm IP của client vào X-Forwarded-For mà giữ
// nguyên header client tự gửi, nên địa chỉ có thể bị giả cho đến khi
// proxy đứng trước Next ghi đè header; không được mở Next ra ngoài khi
// chưa có proxy đó, đổi khi có Caddy ở M0-D
func clientAddress(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if raw == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil {
			raw = host
		} else {
			raw = r.RemoteAddr
		}
	} else if i := strings.LastIndexByte(raw, ','); i >= 0 {
		raw = strings.TrimSpace(raw[i+1:])
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return ""
	}
	return addr.Unmap().WithZone("").String()
}
