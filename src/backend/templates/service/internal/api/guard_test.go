// Khi chép mẫu: không phải thay gì ngoài đường dẫn import; test tự đọc hợp đồng và bảng routes của service.

package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"uuid"

	"minibox/pkg/authn"
	"minibox/pkg/currentuser"
	"minibox/templates/service/internal/api/gen"
)

const guardIssuer = "https://identity.test"

// guardKeys là KeySource một khóa cho test.
type guardKeys struct{ key *ecdsa.PrivateKey }

func (k guardKeys) PublicKey(_ context.Context, kid string) (*ecdsa.PublicKey, error) {
	if kid != authn.KeyID(&k.key.PublicKey) {
		return nil, errors.New("kid lạ")
	}
	return &k.key.PublicKey, nil
}

func newGuardKeys(t *testing.T) guardKeys {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return guardKeys{key}
}

// token ký access token của nhân viên id với các cách xác thực amr và quyền theo phạm vi perms.
func (k guardKeys) token(t *testing.T, id uuid.UUID, amr []string, perms map[string][]string) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": guardIssuer, "aud": []string{"minibox"}, "sub": id.String(), "kind": "staff",
		"auth_time": now.Unix(), "amr": amr, "perms": perms,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	})
	tok.Header["kid"] = authn.KeyID(&k.key.PublicKey)
	s, err := tok.SignedString(k.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setRoute khai thêm một route chỉ cho test đang chạy.
func setRoute(t *testing.T, operationID string, a access) {
	t.Helper()
	if _, exists := routes[operationID]; exists {
		t.Fatalf("route %s đã có trong bảng thật", operationID)
	}
	routes[operationID] = a
	t.Cleanup(func() { delete(routes, operationID) })
}

// TestGuardTableMatchesContract kiểm bảng routes khớp hợp đồng: đủ operation,
// route nào cũng khai quyền, route có quyền .manage đều chống trùng với mã
// thành công có trong hợp đồng và header Idempotency-Key bắt buộc dạng UUID; body đã khai thì
// bắt buộc.
func TestGuardTableMatchesContract(t *testing.T) {
	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	inContract := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.OperationID == "" {
				t.Errorf("%s %s thiếu operationId", method, path)
				continue
			}
			// Mã sinh truyền operation id viết hoa chữ đầu cho strict middleware.
			id := strings.ToUpper(op.OperationID[:1]) + op.OperationID[1:]
			inContract[id] = true
			a, ok := routes[id]
			if !ok || a.permission == "" {
				t.Errorf("%s %s: operation %s chưa khai quyền trong routes", method, path, id)
			}
			if strings.HasSuffix(a.permission, ".manage") != (a.onceStatus != 0) {
				t.Errorf("%s có quyền %s nhưng onceStatus = %d", id, a.permission, a.onceStatus)
			}
			if a.onceStatus != 0 && op.Responses.Status(a.onceStatus) == nil {
				t.Errorf("hợp đồng của %s không có mã %d", id, a.onceStatus)
			}
			if op.RequestBody != nil && !op.RequestBody.Value.Required {
				t.Errorf("hợp đồng của %s khai body nhưng không bắt buộc", id)
			}
			if a.onceStatus != 0 {
				key := op.Parameters.GetByInAndName("header", "Idempotency-Key")
				if key == nil || !key.Required || key.Schema.Value.Format != "uuid" {
					t.Errorf("hợp đồng của %s phải bắt buộc Idempotency-Key dạng uuid: %+v", id, key)
				}
			}
		}
	}
	for id := range routes {
		if !inContract[id] {
			t.Errorf("routes khai %s không có trong hợp đồng", id)
		}
	}
}

func TestGuard(t *testing.T) {
	const perm = "sample.test.read"
	setRoute(t, "TestPermission", access{permission: perm})
	setRoute(t, "TestNoPermission", access{})

	keys := newGuardKeys(t)
	mw := guard(authn.NewVerifierWithKeys(guardIssuer, "minibox", keys))
	pwd, mfa := []string{"pwd"}, []string{"pwd", "mfa"}
	granted := map[string][]string{"*": {perm}}
	full := keys.token(t, uuid.NewV7(), mfa, granted)

	for _, c := range []struct {
		name, operation, token string
		status                 int // 200 nghĩa là handler được gọi
		code                   string
	}{
		{"không khai, không token", "TestUndeclared", "", 403, "forbidden"},
		{"không khai, đủ quyền", "TestUndeclared", full, 403, "forbidden"},
		{"quên khai quyền", "TestNoPermission", full, 403, "forbidden"},
		{"thiếu token", "TestPermission", "", 401, "unauthorized"},
		{"token hỏng", "TestPermission", "khong.phai.jwt", 401, "unauthorized"},
		{"chưa MFA xét trước quyền", "TestPermission", keys.token(t, uuid.NewV7(), pwd, nil), 403, "mfa_required"},
		{"thiếu quyền", "TestPermission", keys.token(t, uuid.NewV7(), mfa, nil), 403, "forbidden"},
		{"quyền chỉ trong một kho", "TestPermission", keys.token(t, uuid.NewV7(), mfa, map[string][]string{"wh:kho-hn": {perm}}), 403, "forbidden"},
		{"đủ quyền", "TestPermission", full, 200, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			called, hasUser := false, false
			next := func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, _ any) (any, error) {
				called = true
				_, hasUser = currentuser.From(ctx)
				return "kết quả", nil
			}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			if c.token != "" {
				r.Header.Set("Authorization", "Bearer "+c.token)
			}
			w := httptest.NewRecorder()
			resp, err := mw(next, c.operation)(r.Context(), w, r, nil)
			if c.status == http.StatusOK {
				if !called || !hasUser || err != nil || resp != "kết quả" {
					t.Fatalf("called = %v, hasUser = %v, resp = %v, err = %v", called, hasUser, resp, err)
				}
				return
			}
			if err != nil {
				writeError(w, r, err) // như ResponseErrorHandlerFunc của strict server
			}
			if called || resp != nil {
				t.Fatalf("bị chặn nhưng called = %v, resp = %v", called, resp)
			}
			wantProblem(t, w, c.status, c.code)
		})
	}
}
