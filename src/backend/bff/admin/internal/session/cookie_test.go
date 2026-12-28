package session

import (
	"bytes"
	"compress/flate"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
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

	// Cùng khóa, dữ liệu hợp lệ đã nén nhưng niêm phong với AAD khác tên cookie.
	rawJSON, err := json.Marshal(testData())
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	fw, err := flate.NewWriter(&compressed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(rawJSON); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	plain := compressed.Bytes()
	nonce := make([]byte, c.aead.NonceSize())
	seal := func(aad []byte) *http.Cookie {
		n := bytes.Clone(nonce)
		return &http.Cookie{
			Name:  cookieName,
			Value: base64.RawURLEncoding.EncodeToString(c.aead.Seal(n, n, plain, aad)),
		}
	}
	correctAAD := seal([]byte(cookieName))
	wrongAAD := seal([]byte("other"))
	// Không AAD: Open bỏ AAD sẽ chấp nhận giá trị này, nên test bắt được lỗi đó.
	noAAD := seal(nil)

	// Ca đối chứng: đúng AAD thì Read phải chấp nhận.
	if got, ok := readWith(c, correctAAD); !ok || got.AccessToken != testData().AccessToken ||
		got.RefreshToken != testData().RefreshToken {
		t.Fatalf("đúng AAD: want accept, got ok=%v %+v", ok, got)
	}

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
	// Chuỗi ngẫu nhiên không nén được: kể cả đã nén vẫn vượt 4096 byte.
	random := make([]byte, 5000)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	d.AccessToken = base64.RawURLEncoding.EncodeToString(random)
	if err := newCodec(t, 1).Write(httptest.NewRecorder(), d); err == nil {
		t.Fatal("want error")
	}
}

// randomScopeCode sinh mã phạm vi 40 ký tự ngẫu nhiên theo mẫu
// ^[a-z0-9][a-z0-9-]{0,39}$.
func randomScopeCode(t *testing.T) string {
	t.Helper()
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	code := make([]byte, 40)
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			t.Fatal(err)
		}
		code[i] = alphabet[n.Int64()]
	}
	return string(code)
}

// jwtWithPerms dựng access token JWT chứa perms gồm 50 phạm vi
// wh:<mã 40 ký tự ngẫu nhiên>, mỗi phạm vi đủ 6 quyền.
func jwtWithPerms(t *testing.T) string {
	t.Helper()
	allPerms := []string{
		"identity.staff.read", "identity.staff.manage", "identity.assignment.manage",
		"identity.role.read", "identity.role.manage", "identity.audit.read",
	}
	perms := make(map[string][]string, 50)
	for range 50 {
		perms["wh:"+randomScopeCode(t)] = allPerms
	}
	enc := base64.RawURLEncoding
	header, err := json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT", "kid": "test"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"iss": "minibox-identity", "sub": "00000000-0000-0000-0000-000000000001",
		"aud": "minibox", "exp": 2147483647, "iat": 2147483000,
		"jti": "00000000-0000-0000-0000-000000000002", "kind": "staff",
		"auth_time": 2147483000, "amr": []string{"pwd", "mfa"}, "perms": perms,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Chữ ký ES256 là 64 byte ngẫu nhiên không nén được.
	signature := make([]byte, 64)
	if _, err := rand.Read(signature); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s.%s.%s", enc.EncodeToString(header), enc.EncodeToString(payload),
		enc.EncodeToString(signature))
}

func TestWriteReadCompressed(t *testing.T) {
	c := newCodec(t, 1)
	want := testData()
	want.AccessToken = jwtWithPerms(t)
	// Refresh token thật là 32 byte ngẫu nhiên (NewSecret), base64 URL không đệm.
	refresh := make([]byte, 32)
	if _, err := rand.Read(refresh); err != nil {
		t.Fatal(err)
	}
	want.RefreshToken = base64.RawURLEncoding.EncodeToString(refresh)

	w := httptest.NewRecorder()
	if err := c.Write(w, want); err != nil {
		t.Fatalf("Write 50 phạm vi: %v", err)
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("want 1 cookie, got %d", len(cs))
	}
	if n := len(cs[0].String()); n >= 4096 {
		t.Fatalf("cookie size %d", n)
	}
	got, ok := readWith(c, cs[0])
	if !ok || got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		!got.AccessTokenExpiresAt.Equal(want.AccessTokenExpiresAt) ||
		!got.SessionExpiresAt.Equal(want.SessionExpiresAt) {
		t.Fatalf("round trip mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestReadRejectsUncompressed(t *testing.T) {
	c := newCodec(t, 1)
	// Định dạng cũ: JSON mã hóa thẳng, không nén, đúng khóa và AAD.
	plain, err := json.Marshal(testData())
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	ck := &http.Cookie{
		Name:  cookieName,
		Value: base64.RawURLEncoding.EncodeToString(c.aead.Seal(nonce, nonce, plain, []byte(cookieName))),
	}
	if _, ok := readWith(c, ck); ok {
		t.Fatal("định dạng cũ không nén: want false")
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
