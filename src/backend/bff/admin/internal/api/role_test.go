package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"minibox/bff/admin/internal/clients/identity"
)

const (
	roleAnhID = "0193e5a0-0000-7000-8000-000000000014"
	roleDucID = "0193e5a0-0000-7000-8000-000000000015"
)

// roleWarehouseJSON là vai trò kho identity giả trả về ở danh sách:
// chưa có quyền, version 1, hai người giữ nhưng holders ở danh sách
// luôn rỗng như identity thật.
const roleWarehouseJSON = `{"code":"warehouse","name":"Nhân viên kho","description":"Nhập, xuất, giữ hàng, điều chuyển, kiểm kê, đóng gói","limitation":"Trong phạm vi kho được giao.","permissions":[],"holderCount":2,"version":1,"holders":[]}`

// roleSalesJSON là vai trò bán hàng identity giả trả về ở chi tiết:
// một quyền, version 4, hai người giữ: Đức giới hạn một farm và Ánh
// toàn hệ thống (cả hai danh sách phạm vi đều rỗng).
const roleSalesJSON = `{"code":"sales","name":"Bán hàng và CSKH","description":"Tạo và xác nhận đơn, giải quyết yêu cầu","limitation":"Không tự xác nhận tiền vào nếu không được cấp quyền.","permissions":["identity.staff.read"],"holderCount":2,"version":4,"holders":[{"id":"` + roleDucID + `","displayName":"Đức","farms":["farm-01"],"warehouses":[]},{"id":"` + roleAnhID + `","displayName":"Ánh","farms":[],"warehouses":[]}]}`

// roleListJSON là body GET /roles của identity giả: hai vai trò.
const roleListJSON = `{"items":[` + roleWarehouseJSON + `,` + roleSalesJSON + `]}`

// changeRoleJSON là body trình duyệt gửi khi sửa tập quyền warehouse
// kèm version đã đọc là 1 và hai quyền; thứ tự gửi lên phải nguyên tới
// identity để test so cả nội dung, không chỉ đếm phần tử.
const changeRoleJSON = `{"version":1,"permissions":["identity.audit.read","identity.staff.read"]}`

// roleHolderJSON là hình dạng một người giữ vai trò trên đường truyền.
type roleHolderJSON struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Farms       []string `json:"farms"`
	Warehouses  []string `json:"warehouses"`
}

// roleJSON là hình dạng một vai trò trên đường truyền để so cả nội dung.
type roleJSON struct {
	Code        string           `json:"code"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Limitation  string           `json:"limitation"`
	Permissions []string         `json:"permissions"`
	HolderCount int              `json:"holderCount"`
	Version     int              `json:"version"`
	Holders     []roleHolderJSON `json:"holders"`
}

// wantWarehouseList là vai trò warehouse kỳ vọng BFF chuyển nguyên ở danh sách.
var wantWarehouseList = roleJSON{
	Code: "warehouse", Name: "Nhân viên kho",
	Description: "Nhập, xuất, giữ hàng, điều chuyển, kiểm kê, đóng gói",
	Limitation:  "Trong phạm vi kho được giao.",
	Permissions: []string{}, HolderCount: 2, Version: 1,
	Holders: []roleHolderJSON{},
}

// wantSalesDetail là vai trò sales kỳ vọng BFF chuyển nguyên ở chi tiết;
// Đức giới hạn farm-01, Ánh toàn hệ thống.
var wantSalesDetail = roleJSON{
	Code: "sales", Name: "Bán hàng và CSKH",
	Description: "Tạo và xác nhận đơn, giải quyết yêu cầu",
	Limitation:  "Không tự xác nhận tiền vào nếu không được cấp quyền.",
	Permissions: []string{"identity.staff.read"}, HolderCount: 2, Version: 4,
	Holders: []roleHolderJSON{
		{ID: roleDucID, DisplayName: "Đức", Farms: []string{"farm-01"}, Warehouses: []string{}},
		{ID: roleAnhID, DisplayName: "Ánh", Farms: []string{}, Warehouses: []string{}},
	},
}

// roleCapture ghi lại request identity nhận được để test khẳng định BFF
// gửi đúng bearer của phiên, đúng mã vai trò và đúng body trình duyệt gửi.
type roleCapture struct {
	listAuth   string
	getAuth    string
	getCode    string
	changeAuth string
	changeCode string
	changeBody identity.ChangeRoleRequest
	changeKey  string
}

// setRoleHandlers đặt ba route role của identity giả dùng chung bộ ghi bắt;
// bearer lạ bị trả 401 unauthorized như identity thật.
func setRoleHandlers(e *testEnv, c *roleCapture) {
	checkAuth := func(r *http.Request) bool {
		auth := r.Header.Get("Authorization")
		return auth == "Bearer "+accessTok || auth == "Bearer AT-new"
	}
	e.f.set("GET /roles", func(w http.ResponseWriter, r *http.Request) {
		c.listAuth = r.Header.Get("Authorization")
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, roleListJSON)
	})
	e.f.set("GET /roles/sales", func(w http.ResponseWriter, r *http.Request) {
		c.getAuth = r.Header.Get("Authorization")
		c.getCode = strings.TrimPrefix(r.URL.Path, "/roles/")
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, roleSalesJSON)
	})
	e.f.set("PUT /roles/warehouse/permissions", func(w http.ResponseWriter, r *http.Request) {
		c.changeKey = r.Header.Get("Idempotency-Key")
		c.changeAuth = r.Header.Get("Authorization")
		parts := strings.Split(r.URL.Path, "/")
		c.changeCode = parts[2]
		_ = json.NewDecoder(r.Body).Decode(&c.changeBody)
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// decodeRoleList đọc body danh sách vai trò BFF trả về.
func decodeRoleList(t *testing.T, body string) []roleJSON {
	t.Helper()
	var out struct {
		Items []roleJSON `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return out.Items
}

// decodeRole đọc body một vai trò BFF trả về.
func decodeRole(t *testing.T, body string) roleJSON {
	t.Helper()
	var out roleJSON
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return out
}

// wantChangeRoleBody là body sửa quyền BFF phải chuyển nguyên tới identity
// khi trình duyệt gửi changeRoleJSON.
func wantChangeRoleBody() identity.ChangeRoleRequest {
	return identity.ChangeRoleRequest{
		Version:     1,
		Permissions: []string{"identity.audit.read", "identity.staff.read"},
	}
}

// TestRoleListForwardsData kiểm danh sách hai vai trò được chuyển nguyên
// về trình duyệt: đủ trường, đúng nội dung tập quyền và holderCount.
func TestRoleListForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	res := e.do(t, "GET", "/api/roles", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", ct)
	}
	if got, want := decodeRoleList(t, body), []roleJSON{wantWarehouseList, wantSalesDetail}; !reflect.DeepEqual(got, want) {
		t.Errorf("items = %+v, muốn %+v", got, want)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.listAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.listAuth)
	}
	if n := e.f.count("GET /roles"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestRoleGetForwardsData kiểm chi tiết vai trò sales được chuyển nguyên
// về trình duyệt kèm đúng mã và hai người giữ có phạm vi khác nhau:
// Đức giới hạn farm-01, Ánh toàn hệ thống.
func TestRoleGetForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	res := e.do(t, "GET", "/api/roles/sales", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got := decodeRole(t, body); !reflect.DeepEqual(got, wantSalesDetail) {
		t.Errorf("role = %+v, muốn %+v", got, wantSalesDetail)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.getAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.getAuth)
	}
	if c.getCode != "sales" {
		t.Errorf("identity nhận code %q, muốn sales", c.getCode)
	}
}

// TestRoleReadForbiddenKeepsCode kiểm identity trả 403 forbidden ở cả
// list và get thì BFF giữ nguyên status và mã, không đụng cookie.
func TestRoleReadForbiddenKeepsCode(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/roles", "GET /roles"},
		{"get", "/api/roles/sales", "GET /roles/sales"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusForbidden, "forbidden")
			})
			res := e.do(t, "GET", tc.path, "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusForbidden, "forbidden")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1 (403 vẫn tới identity)", n)
			}
		})
	}
}

// TestRoleReadNotFoundKeepsCode kiểm mã lạ: identity trả 404 not_found
// ở get thì BFF giữ nguyên status và mã, không đụng cookie.
func TestRoleReadNotFoundKeepsCode(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	e.f.set("GET /roles/khong-co", func(w http.ResponseWriter, r *http.Request) {
		c.getAuth = r.Header.Get("Authorization")
		c.getCode = strings.TrimPrefix(r.URL.Path, "/roles/")
		problem(w, http.StatusNotFound, "not_found")
	})
	res := e.do(t, "GET", "/api/roles/khong-co", "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusNotFound, "not_found")
	wantNoSetCookie(t, res)
	if c.getAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.getAuth)
	}
	if c.getCode != "khong-co" {
		t.Errorf("identity nhận code %q, muốn khong-co", c.getCode)
	}
}

// TestRoleReadRequiresSession kiểm thiếu phiên: 401 session_expired ở cả
// list và get, không gọi identity.
func TestRoleReadRequiresSession(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/roles", "GET /roles"},
		{"get", "/api/roles/sales", "GET /roles/sales"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setRoleHandlers(e, &roleCapture{})
			res := e.do(t, "GET", tc.path, "", nil)
			wantProblem(t, res, http.StatusUnauthorized, "session_expired")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu phiên", n)
			}
		})
	}
}

// TestRoleReadIdentityDownIsUnavailable kiểm identity không liên lạc
// được: 503 service_unavailable ở cả list và get, giữ nguyên cookie.
func TestRoleReadIdentityDownIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"list", "/api/roles"},
		{"get", "/api/roles/sales"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setRoleHandlers(e, &roleCapture{})
			e.f.srv.Close()
			res := e.do(t, "GET", tc.path, "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestRoleReadBadJSONIsUnavailable kiểm identity trả 200 với body không
// phải JSON ở cả list và get thì BFF trả 503 service_unavailable và
// không đụng cookie.
func TestRoleReadBadJSONIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/roles", "GET /roles"},
		{"get", "/api/roles/sales", "GET /roles/sales"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("không phải json"))
			})
			res := e.do(t, "GET", tc.path, "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestRoleChangeForwardsData kiểm sửa tập quyền warehouse: BFF chuyển
// nguyên version và hai quyền tới identity kèm đúng mã, trả 204 không
// body và không đụng cookie.
func TestRoleChangeForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if body != "" {
		t.Errorf("body = %q, muốn rỗng", body)
	}
	wantNoSetCookie(t, res)
	if c.changeAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.changeAuth)
	}
	if c.changeCode != "warehouse" {
		t.Errorf("identity nhận code %q, muốn warehouse", c.changeCode)
	}
	if got, want := c.changeBody, wantChangeRoleBody(); !reflect.DeepEqual(got, want) {
		t.Errorf("body tới identity = %+v, muốn %+v", got, want)
	}
	if n := e.f.count("PUT /roles/warehouse/permissions"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestRoleChangeOwnerImmutableKeeps409 kiểm sửa vai trò Chủ shop:
// identity trả 409 role_immutable thì BFF giữ nguyên status và mã,
// không đụng cookie, identity vẫn được gọi một lần.
func TestRoleChangeOwnerImmutableKeeps409(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	e.f.set("PUT /roles/owner/permissions", func(w http.ResponseWriter, r *http.Request) {
		c.changeAuth = r.Header.Get("Authorization")
		parts := strings.Split(r.URL.Path, "/")
		c.changeCode = parts[2]
		_ = json.NewDecoder(r.Body).Decode(&c.changeBody)
		problem(w, http.StatusConflict, "role_immutable")
	})
	res := e.do(t, "PUT", "/api/roles/owner/permissions", changeRoleJSON, withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusConflict, "role_immutable")
	wantNoSetCookie(t, res)
	if c.changeAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.changeAuth)
	}
	if c.changeCode != "owner" {
		t.Errorf("identity nhận code %q, muốn owner", c.changeCode)
	}
	if got, want := c.changeBody, wantChangeRoleBody(); !reflect.DeepEqual(got, want) {
		t.Errorf("body tới identity = %+v, muốn %+v", got, want)
	}
	if n := e.f.count("PUT /roles/owner/permissions"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1 (role_immutable vẫn tới identity)", n)
	}
}

// TestRoleChangeStepUpKeepsCookie kiểm identity trả 401 step_up_required
// khi sửa quyền thì BFF giữ nguyên status và mã, giữ nguyên cookie phiên.
func TestRoleChangeStepUpKeepsCookie(t *testing.T) {
	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	e.f.set("PUT /roles/warehouse/permissions", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusUnauthorized, "step_up_required")
	})
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusUnauthorized, "step_up_required")
	wantNoSetCookie(t, res)
	if n := e.f.count("PUT /roles/warehouse/permissions"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1 (step_up_required vẫn tới identity)", n)
	}
}

// TestRoleChangeKeepsErrorCodes kiểm sửa quyền khi identity trả 403
// forbidden, 400 permission_unknown, 409 conflict và 404 not_found thì
// BFF giữ nguyên từng status và mã, không đụng cookie.
func TestRoleChangeKeepsErrorCodes(t *testing.T) {
	cases := []struct {
		name, path, route string
		status            int
		code              string
	}{
		{"thiếu quyền", "/api/roles/warehouse/permissions", "PUT /roles/warehouse/permissions", http.StatusForbidden, "forbidden"},
		{"mã quyền lạ", "/api/roles/warehouse/permissions", "PUT /roles/warehouse/permissions", http.StatusBadRequest, "permission_unknown"},
		{"version cũ", "/api/roles/warehouse/permissions", "PUT /roles/warehouse/permissions", http.StatusConflict, "conflict"},
		{"mã vai trò lạ", "/api/roles/khong-co/permissions", "PUT /roles/khong-co/permissions", http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setRoleHandlers(e, &roleCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, tc.status, tc.code)
			})
			res := e.do(t, "PUT", tc.path, changeRoleJSON, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, tc.status, tc.code)
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestRoleChangeRequiresSession kiểm thiếu phiên khi sửa quyền: 401
// session_expired, không gọi identity.
func TestRoleChangeRequiresSession(t *testing.T) {
	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, nil)
	wantProblem(t, res, http.StatusUnauthorized, "session_expired")
	wantNoSetCookie(t, res)
	if n := e.f.count("PUT /roles/warehouse/permissions"); n != 0 {
		t.Errorf("gọi identity %d lần khi thiếu phiên", n)
	}
}

// TestRoleChangeMissingOriginIs403 kiểm sửa quyền thiếu Origin bị chặn
// 403 origin_rejected trước handler và identity, không đụng cookie.
func TestRoleChangeMissingOriginIs403(t *testing.T) {
	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, func(r *http.Request) {
		r.Header.Del("Origin")
		r.AddCookie(e.cookie(t, freshData()))
	})
	wantProblem(t, res, http.StatusForbidden, "origin_rejected")
	wantNoSetCookie(t, res)
	if n := e.f.count("PUT /roles/warehouse/permissions"); n != 0 {
		t.Errorf("gọi identity %d lần khi thiếu Origin", n)
	}
}

// TestRoleChangeIdentityDownIsUnavailable kiểm identity không liên lạc
// được khi sửa quyền: 503 service_unavailable, giữ nguyên cookie.
func TestRoleChangeIdentityDownIsUnavailable(t *testing.T) {
	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	e.f.srv.Close()
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	wantNoSetCookie(t, res)
}

// TestRoleInvalidCodeIs400 kiểm mã vai trò ngoài pattern ở cả get và put
// bị bộ kiểm hợp đồng chặn 400 invalid_request trước handler và identity.
func TestRoleInvalidCodeIs400(t *testing.T) {
	cases := []struct {
		name, method, path, body string
	}{
		{"get code hoa", "GET", "/api/roles/Warehouse", ""},
		{"put code hoa", "PUT", "/api/roles/Warehouse/permissions", changeRoleJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setRoleHandlers(e, &roleCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.total(); n != 0 {
				t.Errorf("gọi identity %d lần khi code hỏng", n)
			}
		})
	}
}

// TestRoleChangeInvalidBody kiểm body sửa quyền thiếu trường, thừa trường
// hoặc sai kiểu bị bộ kiểm hợp đồng chặn 400 invalid_request mà không
// gọi identity và không đụng cookie.
func TestRoleChangeInvalidBody(t *testing.T) {
	cases := []struct {
		name, body string
	}{
		{"thiếu version", `{"permissions":["identity.staff.read"]}`},
		{"thiếu permissions", `{"version":1}`},
		{"trường lạ", `{"version":1,"permissions":["identity.staff.read"],"x":1}`},
		{"version dấu chấm", `{"version":1.0,"permissions":["identity.staff.read"]}`},
		{"permissions không phải mảng", `{"version":1,"permissions":"identity.staff.read"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setRoleHandlers(e, &roleCapture{})
			res := e.do(t, "PUT", "/api/roles/warehouse/permissions", tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.count("PUT /roles/warehouse/permissions"); n != 0 {
				t.Errorf("gọi identity %d lần khi body hỏng", n)
			}
		})
	}
}

// TestRoleReadRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn khi
// đọc vai trò: identity nhận bearer đã làm mới và cookie mới được ghi.
func TestRoleReadRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	res := e.do(t, "GET", "/api/roles", "", withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got, want := decodeRoleList(t, body), []roleJSON{wantWarehouseList, wantSalesDetail}; !reflect.DeepEqual(got, want) {
		t.Errorf("items = %+v, muốn %+v", got, want)
	}
	if c.listAuth != "Bearer AT-new" {
		t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", c.listAuth)
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
	}
	assertNewSessionCookie(t, e.codec, res)
}

// TestRoleChangeRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn khi
// sửa quyền: identity nhận bearer đã làm mới và cookie mới được ghi.
func TestRoleChangeRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &roleCapture{}
	setRoleHandlers(e, c)
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if c.changeAuth != "Bearer AT-new" {
		t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", c.changeAuth)
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
	}
	assertNewSessionCookie(t, e.codec, res)
}

// TestRoleLogsNoTokens kiểm log BFF không chứa access token hay refresh
// token dù đọc và sửa thành công hay bị từ chối.
func TestRoleLogsNoTokens(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	cookie := withCookie(e.cookie(t, freshData()))
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/roles", ""},
		{"GET", "/api/roles/sales", ""},
		{"PUT", "/api/roles/warehouse/permissions", changeRoleJSON},
	} {
		res := e.do(t, tc.method, tc.path, tc.body, cookie)
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	e.f.set("PUT /roles/warehouse/permissions", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusUnauthorized, "step_up_required")
	})
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, cookie)
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()

	out := logs.String()
	for _, secret := range []string{accessTok, refreshTok} {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa token %q: %s", secret, out)
		}
	}
}

// roleBrowserKey là khóa chống trùng trình duyệt gửi khi sửa tập quyền.
const roleBrowserKey = "0193e5a0-0000-7000-8000-0000000000b2"

// TestRoleChangeForwardsBrowserKey kiểm sửa tập quyền: trình duyệt gửi khóa
// cho trước thì identity nhận đúng khóa đó; không gửi thì nhận một UUID.
func TestRoleChangeForwardsBrowserKey(t *testing.T) {
	t.Run("khóa của trình duyệt", func(t *testing.T) {
		e := newEnv(t)
		c := &roleCapture{}
		setRoleHandlers(e, c)
		res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withIdempotencyKey(roleBrowserKey, e.cookie(t, freshData())))
		body := readBody(t, res)
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d; body %s", res.StatusCode, body)
		}
		if c.changeKey != roleBrowserKey {
			t.Errorf("identity nhận Idempotency-Key = %q, muốn khóa của trình duyệt %q", c.changeKey, roleBrowserKey)
		}
		if n := e.f.count("PUT /roles/warehouse/permissions"); n != 1 {
			t.Errorf("gọi identity %d lần, muốn 1", n)
		}
	})
	t.Run("không gửi khóa", func(t *testing.T) {
		e := newEnv(t)
		c := &roleCapture{}
		setRoleHandlers(e, c)
		res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withCookie(e.cookie(t, freshData())))
		body := readBody(t, res)
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d; body %s", res.StatusCode, body)
		}
		if c.changeKey == "" {
			t.Errorf("identity không nhận Idempotency-Key khi trình duyệt không gửi")
		}
		if n := e.f.count("PUT /roles/warehouse/permissions"); n != 1 {
			t.Errorf("gọi identity %d lần, muốn 1", n)
		}
	})
}

// TestRoleChangeInvalidBrowserKeyIs400 kiểm sửa tập quyền: khóa `abc` bị bộ
// kiểm hợp đồng chặn 400 invalid_request trước handler, identity không bị
// gọi và cookie không bị đụng.
func TestRoleChangeInvalidBrowserKeyIs400(t *testing.T) {
	e := newEnv(t)
	setRoleHandlers(e, &roleCapture{})
	res := e.do(t, "PUT", "/api/roles/warehouse/permissions", changeRoleJSON, withIdempotencyKey("abc", e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusBadRequest, "invalid_request")
	wantNoSetCookie(t, res)
	if n := e.f.count("PUT /roles/warehouse/permissions"); n != 0 {
		t.Errorf("gọi identity %d lần khi khóa hỏng", n)
	}
}
