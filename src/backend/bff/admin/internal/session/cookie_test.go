package session

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func testData() Data {
	return Data{
		AccessToken:          strings.Repeat("a", 400),
		AccessTokenExpiresAt: time.Date(2026, 12, 22, 10, 5, 0, 0, time.UTC),
		RefreshToken:         strings.Repeat("r", 43),
		SessionExpiresAt:     time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC),
	}
}

func newCodec(t *testing.T, b byte) *Codec {
	t.Helper()
	c, err := NewCodec(testKey(b))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, c *Codec) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if err := c.Write(w, testData()); err != nil {
		t.Fatal(err)
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("want 1 cookie, got %d", len(cs))
	}
	return cs[0]
}

func readWith(c *Codec, ck *http.Cookie) (Data, bool) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(ck)
	return c.Read(r)
}

func TestRoundTrip(t *testing.T) {
	c := newCodec(t, 1)
	got, ok := readWith(c, write(t, c))
	want := testData()
	if !ok || got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		!got.AccessTokenExpiresAt.Equal(want.AccessTokenExpiresAt) ||
		!got.SessionExpiresAt.Equal(want.SessionExpiresAt) {
		t.Fatalf("round trip mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestReadRejects(t *testing.T) {
	c := newCodec(t, 1)
	ck := write(t, c)

	tampered := *ck
	b := []byte(ck.Value)
	i := len(b) / 2
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	tampered.Value = string(b)

	otherCk := write(t, newCodec(t, 2))

	// Cùng khóa, dữ liệu hợp lệ nhưng niêm phong với AAD khác tên cookie.
	plain, err := json.Marshal(testData())
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, c.aead.NonceSize())
	seal := func(aad []byte) *http.Cookie {
		n := bytes.Clone(nonce)
		return &http.Cookie{
			Name:  cookieName,
			Value: base64.RawURLEncoding.EncodeToString(c.aead.Seal(n, n, plain, aad)),
		}
	}
	wrongAAD := seal([]byte("other"))
	// Không AAD: Open bỏ AAD sẽ chấp nhận giá trị này, nên test bắt được lỗi đó.
	noAAD := seal(nil)

	cases := map[string]struct {
		c  *Codec
		ck *http.Cookie
	}{
		"sửa một byte": {c, &tampered},
		"sai khóa":     {c, otherCk},
		"sai AAD":      {c, wrongAAD},
		"không AAD":    {c, noAAD},
		"rỗng":         {c, &http.Cookie{Name: ck.Name, Value: ""}},
		"quá ngắn":     {c, &http.Cookie{Name: ck.Name, Value: "AAAA"}},
		"không base64": {c, &http.Cookie{Name: ck.Name, Value: "!!!"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := readWith(tc.c, tc.ck); ok {
				t.Fatal("want false")
			}
		})
	}

	if _, ok := c.Read(httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Fatal("no cookie: want false")
	}
}

func TestCookieAttributes(t *testing.T) {
	ck := write(t, newCodec(t, 1))
	if ck.Name != "__Host-minibox_admin" || ck.Path != "/" || ck.Domain != "" ||
		!ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode {
		t.Fatalf("bad attributes: %+v", ck)
	}
	if !ck.Expires.Equal(testData().SessionExpiresAt) {
		t.Fatalf("Expires = %v", ck.Expires)
	}
	if n := len(ck.String()); n >= 4096 {
		t.Fatalf("cookie size %d", n)
	}
}

func TestNewCodecKeyLength(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewCodec(make([]byte, n)); err == nil {
			t.Fatalf("len %d: want error", n)
		}
	}
}

func TestWriteTooLarge(t *testing.T) {
	d := testData()
	d.AccessToken = strings.Repeat("a", 5000)
	if err := newCodec(t, 1).Write(httptest.NewRecorder(), d); err == nil {
		t.Fatal("want error")
	}
}

func TestClear(t *testing.T) {
	w := httptest.NewRecorder()
	newCodec(t, 1).Clear(w)
	cs := w.Result().Cookies()
	if len(cs) != 1 || cs[0].Name != "__Host-minibox_admin" || cs[0].MaxAge >= 0 ||
		cs[0].Path != "/" || !cs[0].Secure || !cs[0].HttpOnly {
		t.Fatalf("bad clear cookie: %+v", cs)
	}
}
