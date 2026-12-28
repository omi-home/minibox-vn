package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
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
	"minibox/services/identity/internal/api/gen"
)

const guardIssuer = "https://identity.test"

// guardKeys là KeySource một khóa cho test của guard.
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

func (k guardKeys) token(t *testing.T, now, authTime time.Time, kind string, amr []string, perms map[string][]string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": guardIssuer, "aud": []string{"minibox"}, "sub": uuid.NewV7().String(), "kind": kind,
		"auth_time": authTime.Unix(), "amr": amr, "perms": perms,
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
			if _, ok := routes[id]; !ok {
				t.Errorf("%s %s: operation %s chưa khai trong routes", method, path, id)
			}
		}
	}
	for id := range routes {
		if !inContract[id] {
			t.Errorf("routes khai %s không có trong hợp đồng", id)
		}
	}
}

// TestOnceRoutes kiểm đúng sáu thao tác ghi khai once: mọi route có quyền
// .manage đều có, mã thành công khớp hợp đồng, và chỉ hai thao tác trả link giữ kết quả.
func TestOnceRoutes(t *testing.T) {
	want := map[string]once{
		"CreateStaff":       {status: http.StatusCreated, withhold: true},
		"ChangeAssignments": {status: http.StatusNoContent},
		"LockStaff":         {status: http.StatusNoContent},
		"UnlockStaff":       {status: http.StatusNoContent},
		"ResetStaff":        {status: http.StatusOK, withhold: true},
		"ChangeRole":        {status: http.StatusNoContent},
	}
	for id, a := range routes {
		if strings.HasSuffix(a.permission, ".manage") && a.once == nil {
			t.Errorf("%s có quyền %s nhưng không khai once", id, a.permission)
		}
		w, ok := want[id]
		if ok != (a.once != nil) || (ok && *a.once != w) {
			t.Errorf("%s: once = %+v, muốn %+v (có khai: %v)", id, a.once, w, ok)
		}
	}

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			w, ok := want[strings.ToUpper(op.OperationID[:1])+op.OperationID[1:]]
			if ok && op.Responses.Status(w.status) == nil {
				t.Errorf("hợp đồng của %s không có mã %d", op.OperationID, w.status)
			}
		}
	}
}

// TestCreateStaffExtraPermission kiểm chỉ phân công khác rỗng mới đòi thêm quyền.
func TestCreateStaffExtraPermission(t *testing.T) {
	for _, c := range []struct {
		name        string
		assignments *[]gen.AssignmentInput
		want        string
	}{
		{"không gửi", nil, ""},
		{"rỗng", &[]gen.AssignmentInput{}, ""},
		{"hai phân công", &[]gen.AssignmentInput{{RoleCode: "warehouse"}, {RoleCode: "technical"}}, "identity.assignment.manage"},
	} {
		request := gen.CreateStaffRequestObject{Body: &gen.CreateStaffJSONRequestBody{Assignments: c.assignments}}
		if got := createStaffExtraPermission(request); got != c.want {
			t.Errorf("%s: %q, muốn %q", c.name, got, c.want)
		}
	}
}

func TestGuard(t *testing.T) {
	const perm, extra = "identity.staff.manage", "identity.assignment.manage"
	setRoute(t, "TestSignedIn", access{})
	setRoute(t, "TestPermission", access{permission: perm})
	setRoute(t, "TestStepUp", access{permission: perm, stepUp: true})

	setRoute(t, "TestExtra", access{permission: perm, stepUp: true, extraPermission: func(any) string { return extra }})
	setRoute(t, "TestNoExtra", access{permission: perm, extraPermission: func(any) string { return "" }})

	keys := newGuardKeys(t)
	now := time.Now().Truncate(time.Second)
	mw := guard(authn.NewVerifierWithKeys(guardIssuer, "minibox", keys), func() time.Time { return now })

	pwd, mfa := []string{"pwd"}, []string{"pwd", "mfa"}
	granted := map[string][]string{"*": {perm}}
	fresh, limit, old := now, now.Add(-5*time.Minute), now.Add(-5*time.Minute-time.Second)

	noMFA := keys.token(t, now, fresh, "staff", pwd, granted)
	noMFAOld := keys.token(t, now, old, "staff", pwd, granted)
	noPerm := keys.token(t, now, fresh, "staff", mfa, nil)
	noPermOld := keys.token(t, now, old, "staff", mfa, nil)
	scoped := keys.token(t, now, fresh, "staff", mfa, map[string][]string{"wh:kho-hn": {perm}})
	full := keys.token(t, now, fresh, "staff", mfa, granted)
	fullLimit := keys.token(t, now, limit, "staff", mfa, granted)
	fullOld := keys.token(t, now, old, "staff", mfa, granted)

	both := keys.token(t, now, fresh, "staff", mfa, map[string][]string{"*": {perm, extra}})
	extraScoped := keys.token(t, now, fresh, "staff", mfa, map[string][]string{"*": {perm}, "wh:kho-hn": {extra}})

	cases := []struct {
		name      string
		operation string
		token     string
		status    int // 200 nghĩa là handler được gọi
		code      string
	}{
		{"không khai, không token", "TestUndeclared", "", 403, "forbidden"},
		{"không khai, đủ quyền", "TestUndeclared", full, 403, "forbidden"},
		{"public không cần token", "Login", "", 200, ""},
		{"public bỏ qua token hỏng", "Refresh", "khong.phai.jwt", 200, ""},
		{"preMFA thiếu token", "GetMe", "", 401, "unauthorized"},
		{"preMFA chỉ mật khẩu", "GetMe", noMFA, 200, ""},
		{"route thường thiếu token", "TestSignedIn", "", 401, "unauthorized"},
		{"route thường token hỏng", "TestSignedIn", "khong.phai.jwt", 401, "unauthorized"},
		{"route thường chưa MFA", "TestSignedIn", noMFA, 403, "mfa_required"},
		{"route thường không đòi quyền", "TestSignedIn", noPerm, 200, ""},
		{"chưa MFA xét trước quyền và step-up", "TestStepUp", noMFAOld, 403, "mfa_required"},
		{"thiếu quyền", "TestPermission", noPerm, 403, "forbidden"},
		{"quyền chỉ trong một kho", "TestPermission", scoped, 403, "forbidden"},
		{"đủ quyền", "TestPermission", full, 200, ""},
		{"không đòi step-up thì auth_time cũ vẫn đạt", "TestPermission", fullOld, 200, ""},
		{"thiếu quyền xét trước step-up", "TestStepUp", noPermOld, 403, "forbidden"},
		{"step-up với auth_time cũ", "TestStepUp", fullOld, 401, "step_up_required"},
		{"step-up đúng 5 phút", "TestStepUp", fullLimit, 200, ""},
		{"step-up vừa xác thực", "TestStepUp", full, 200, ""},
		{"thiếu quyền theo nội dung", "TestExtra", full, 403, "forbidden"},
		{"quyền theo nội dung chỉ trong một kho", "TestExtra", extraScoped, 403, "forbidden"},
		{"thiếu quyền theo nội dung xét trước step-up", "TestExtra", fullOld, 403, "forbidden"},
		{"đủ quyền theo nội dung", "TestExtra", both, 200, ""},
		{"nội dung không đòi thêm quyền", "TestNoExtra", full, 200, ""},
	}
	for _, c := range cases {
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
			if err != nil {
				writeError(w, r, err) // như ResponseErrorHandlerFunc của strict server
			}

			if c.status == http.StatusOK {
				if !called || err != nil || resp != "kết quả" {
					t.Fatalf("called = %v, resp = %v, err = %v, body = %s", called, resp, err, w.Body)
				}
				if wantUser := !routes[c.operation].public; hasUser != wantUser {
					t.Errorf("có người dùng trong ctx = %v, muốn %v", hasUser, wantUser)
				}
				return
			}
			if called || resp != nil {
				t.Fatalf("bị chặn nhưng called = %v, resp = %v", called, resp)
			}
			var p struct {
				Code string `json:"code"`
			}
			// Unmarshal cũng bắt trường hợp problem bị ghi hai lần.
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
				t.Fatalf("body = %q: %v", w.Body, err)
			}
			if w.Code != c.status || p.Code != c.code {
				t.Fatalf("%d %q, muốn %d %q", w.Code, p.Code, c.status, c.code)
			}
		})
	}
}
