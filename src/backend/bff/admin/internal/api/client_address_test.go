package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestClientAddress kiểm tách địa chỉ khách: tin phần tử cuối của
// X-Forwarded-For, thiếu header thì lấy IP của RemoteAddr, giá trị hỏng
// thì rỗng.
func TestClientAddress(t *testing.T) {
	cases := []struct {
		name       string
		xff        string
		setXFF     bool
		remoteAddr string
		want       string
	}{
		{"phần tử cuối của X-Forwarded-For", "1.1.1.1, 10.0.0.5", true, "192.0.2.1:1234", "10.0.0.5"},
		{"một giá trị X-Forwarded-For", "198.51.100.20", true, "192.0.2.1:1234", "198.51.100.20"},
		{"khoảng trắng quanh phần tử", " 1.1.1.1 , 10.0.0.5 ", true, "192.0.2.1:1234", "10.0.0.5"},
		{"không có header lấy RemoteAddr", "", false, "203.0.113.7:54321", "203.0.113.7"},
		{"RemoteAddr không có cổng", "", false, "198.51.100.9", "198.51.100.9"},
		{"RemoteAddr IPv6", "", false, "[2001:db8::1]:8080", "2001:db8::1"},
		{"IPv4-mapped IPv6 bỏ tiền tố", "::ffff:198.51.100.20", true, "192.0.2.1:1234", "198.51.100.20"},
		{"zone bị bỏ", "fe80::1%eth0", true, "192.0.2.1:1234", "fe80::1"},
		{"X-Forwarded-For hỏng", "không-phải-ip", true, "192.0.2.1:1234", ""},
		{"phần tử cuối hỏng", "1.1.1.1, hỏng", true, "192.0.2.1:1234", ""},
		{"RemoteAddr hỏng", "", false, "không-phải-ip", ""},
		{"RemoteAddr rỗng", "", false, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
			if tc.setXFF {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			req.RemoteAddr = tc.remoteAddr
			if got := clientAddress(req); got != tc.want {
				t.Errorf("clientAddress(XFF=%q, RemoteAddr=%q) = %q, muốn %q", tc.xff, tc.remoteAddr, got, tc.want)
			}
		})
	}
}
