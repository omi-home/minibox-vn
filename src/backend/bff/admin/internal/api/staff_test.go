package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	staffAnhID     = "0193e5a0-0000-7000-8000-000000000002"
	staffDucID     = "0193e5a0-0000-7000-8000-000000000003"
	staffUnknownID = "0193e5a0-0000-7000-8000-000000000099"
)

// staffAnhJSON là nhân viên Ánh identity giả trả về: có dấu tiếng Việt,
// version 7, hai phân công giới hạn theo kho và theo farm, chưa từng
// đăng nhập sau MFA nên không có lastSignInAt.
const staffAnhJSON = `{"id":"` + staffAnhID + `","displayName":"Ánh","email":"anh@minibox.vn","status":"active","mfaEnabled":false,"version":7,"lastActiveOwner":false,"assignments":[{"roleCode":"warehouse","roleName":"Nhân viên kho","farms":[],"warehouses":["kho-hn","kho-hcm"]},{"roleCode":"technical","roleName":"Kỹ thuật","farms":["farm-01"],"warehouses":[]}]}`

// staffDucJSON là nhân viên Đức identity giả trả về: đã bật MFA và có
// lastSignInAt, bị khóa, là chủ shop đang hoạt động cuối cùng
// (lastActiveOwner true), một phân công giới hạn theo hai farm.
const staffDucJSON = `{"id":"` + staffDucID + `","displayName":"Đức","email":"duc@minibox.vn","status":"locked","mfaEnabled":true,"lastSignInAt":"2026-12-20T08:30:00Z","version":3,"lastActiveOwner":true,"assignments":[{"roleCode":"production","roleName":"Điều phối sản xuất","farms":["farm-01","farm-02"],"warehouses":[]}]}`

// staffListJSON là body GET /staff của identity giả: danh sách hai nhân viên.
const staffListJSON = `{"items":[` + staffAnhJSON + `,` + staffDucJSON + `]}`

var staffDucLastSignIn = "2026-12-20T08:30:00Z"

// staffAssignmentJSON là hình dạng một phân công nhân viên trên đường truyền.
type staffAssignmentJSON struct {
	RoleCode   string   `json:"roleCode"`
	RoleName   string   `json:"roleName"`
	Farms      []string `json:"farms"`
	Warehouses []string `json:"warehouses"`
}

// staffJSON là hình dạng một nhân viên trên đường truyền để so cả nội dung.
type staffJSON struct {
	ID              string                `json:"id"`
	DisplayName     string                `json:"displayName"`
	Email           string                `json:"email"`
	Status          string                `json:"status"`
	MFAEnabled      bool                  `json:"mfaEnabled"`
	LastSignInAt    *string               `json:"lastSignInAt"`
	Version         int                   `json:"version"`
	LastActiveOwner bool                  `json:"lastActiveOwner"`
	Assignments     []staffAssignmentJSON `json:"assignments"`
}

// wantAnh là nhân viên Ánh kỳ vọng BFF chuyển nguyên tới trình duyệt.
var wantAnh = staffJSON{
	ID: staffAnhID, DisplayName: "Ánh", Email: "anh@minibox.vn", Status: "active",
	Version: 7,
	Assignments: []staffAssignmentJSON{
		{RoleCode: "warehouse", RoleName: "Nhân viên kho", Farms: []string{}, Warehouses: []string{"kho-hn", "kho-hcm"}},
		{RoleCode: "technical", RoleName: "Kỹ thuật", Farms: []string{"farm-01"}, Warehouses: []string{}},
	},
}

// wantDuc là nhân viên Đức kỳ vọng BFF chuyển nguyên tới trình duyệt;
// Đức là chủ shop đang hoạt động cuối cùng nên LastActiveOwner là true.
var wantDuc = staffJSON{
	ID: staffDucID, DisplayName: "Đức", Email: "duc@minibox.vn", Status: "locked",
	MFAEnabled: true, LastSignInAt: &staffDucLastSignIn, Version: 3, LastActiveOwner: true,
	Assignments: []staffAssignmentJSON{
		{RoleCode: "production", RoleName: "Điều phối sản xuất", Farms: []string{"farm-01", "farm-02"}, Warehouses: []string{}},
	},
}

// staffCapture ghi lại request identity nhận được để test khẳng định BFF
// gửi đúng bearer của phiên và đúng id trình duyệt yêu cầu.
type staffCapture struct {
	listAuth, getAuth, getID string
}

// setStaffReadHandlers đặt hai route đọc nhân viên của identity giả dùng
// chung bộ ghi bắt; bearer lạ bị trả 401 unauthorized như identity thật.
func setStaffReadHandlers(e *testEnv, c *staffCapture) {
	checkAuth := func(r *http.Request) bool {
		auth := r.Header.Get("Authorization")
		return auth == "Bearer "+accessTok || auth == "Bearer AT-new"
	}
	e.f.set("GET /staff", func(w http.ResponseWriter, r *http.Request) {
		c.listAuth = r.Header.Get("Authorization")
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, staffListJSON)
	})
	e.f.set("GET /staff/"+staffAnhID, func(w http.ResponseWriter, r *http.Request) {
		c.getAuth = r.Header.Get("Authorization")
		c.getID = strings.TrimPrefix(r.URL.Path, "/staff/")
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, staffAnhJSON)
	})
}

// decodeStaffList đọc body danh sách nhân viên BFF trả về.
func decodeStaffList(t *testing.T, body string) []staffJSON {
	t.Helper()
	var out struct {
		Items []staffJSON `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return out.Items
}

// decodeStaff đọc body một nhân viên BFF trả về.
func decodeStaff(t *testing.T, body string) staffJSON {
	t.Helper()
	var out staffJSON
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return out
}

// TestStaffReadListForwardsData kiểm danh sách hai nhân viên được chuyển
// nguyên về trình duyệt: đủ trường, đúng nội dung phân công giới hạn.
func TestStaffReadListForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffCapture{}
	setStaffReadHandlers(e, c)
	res := e.do(t, "GET", "/api/staff", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", ct)
	}
	if got, want := decodeStaffList(t, body), []staffJSON{wantAnh, wantDuc}; !reflect.DeepEqual(got, want) {
		t.Errorf("items = %+v, muốn %+v", got, want)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.listAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.listAuth)
	}
	if e.f.count("GET /staff") != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", e.f.count("GET /staff"))
	}
}

// TestStaffReadGetForwardsData kiểm chi tiết một nhân viên được chuyển
// nguyên về trình duyệt kèm đúng id và phân công giới hạn theo kho/farm.
func TestStaffReadGetForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffCapture{}
	setStaffReadHandlers(e, c)
	res := e.do(t, "GET", "/api/staff/"+staffAnhID, "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got := decodeStaff(t, body); !reflect.DeepEqual(got, wantAnh) {
		t.Errorf("staff = %+v, muốn %+v", got, wantAnh)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.getAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.getAuth)
	}
	if c.getID != staffAnhID {
		t.Errorf("identity nhận id %q, muốn %s", c.getID, staffAnhID)
	}
}

// TestStaffReadForbiddenKeepsCode kiểm identity trả 403 forbidden ở cả
// list và get thì BFF giữ nguyên status và mã, không đụng cookie.
func TestStaffReadForbiddenKeepsCode(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/staff", "GET /staff"},
		{"get", "/api/staff/" + staffAnhID, "GET /staff/" + staffAnhID},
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

// TestStaffReadNotFoundKeepsCode kiểm id lạ: identity trả 404 not_found
// thì BFF giữ nguyên status và mã, không đụng cookie.
func TestStaffReadNotFoundKeepsCode(t *testing.T) {
	e := newEnv(t)
	c := &staffCapture{}
	setStaffReadHandlers(e, c)
	e.f.set("GET /staff/"+staffUnknownID, func(w http.ResponseWriter, r *http.Request) {
		c.getAuth = r.Header.Get("Authorization")
		c.getID = strings.TrimPrefix(r.URL.Path, "/staff/")
		problem(w, http.StatusNotFound, "not_found")
	})
	res := e.do(t, "GET", "/api/staff/"+staffUnknownID, "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusNotFound, "not_found")
	wantNoSetCookie(t, res)
	if c.getAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.getAuth)
	}
	if c.getID != staffUnknownID {
		t.Errorf("identity nhận id %q, muốn %s", c.getID, staffUnknownID)
	}
}

// TestStaffReadInvalidIDIs400 kiểm id không phải UUID bị bộ kiểm hợp đồng
// chặn 400 invalid_request trước khi tới handler và identity.
func TestStaffReadInvalidIDIs400(t *testing.T) {
	e := newEnv(t)
	setStaffReadHandlers(e, &staffCapture{})
	res := e.do(t, "GET", "/api/staff/khong-phai-uuid", "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusBadRequest, "invalid_request")
	wantNoSetCookie(t, res)
	if n := e.f.total(); n != 0 {
		t.Errorf("gọi identity %d lần khi id hỏng", n)
	}
}

// TestStaffReadRequiresSession kiểm thiếu phiên: 401 session_expired ở cả
// list và get, không gọi identity.
func TestStaffReadRequiresSession(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/staff", "GET /staff"},
		{"get", "/api/staff/" + staffAnhID, "GET /staff/" + staffAnhID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffReadHandlers(e, &staffCapture{})
			res := e.do(t, "GET", tc.path, "", nil)
			wantProblem(t, res, http.StatusUnauthorized, "session_expired")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu phiên", n)
			}
		})
	}
}

// TestStaffReadIdentityDownIsUnavailable kiểm identity không liên lạc
// được: 503 service_unavailable ở cả list và get, giữ nguyên cookie.
func TestStaffReadIdentityDownIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"list", "/api/staff"},
		{"get", "/api/staff/" + staffAnhID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffReadHandlers(e, &staffCapture{})
			e.f.srv.Close()
			res := e.do(t, "GET", tc.path, "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestStaffReadBadJSONIsUnavailable kiểm identity trả 200 với body không
// phải JSON ở cả list và get thì BFF trả 503 service_unavailable và không
// đụng cookie, như lỗi decode khiến write trả lỗi trong forward.
func TestStaffReadBadJSONIsUnavailable(t *testing.T) {
	cases := []struct {
		name, path, route string
	}{
		{"list", "/api/staff", "GET /staff"},
		{"get", "/api/staff/" + staffAnhID, "GET /staff/" + staffAnhID},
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

// TestStaffReadRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn:
// identity nhận bearer đã làm mới và cookie mới được ghi.
func TestStaffReadRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &staffCapture{}
	setStaffReadHandlers(e, c)
	res := e.do(t, "GET", "/api/staff", "", withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got, want := decodeStaffList(t, body), []staffJSON{wantAnh, wantDuc}; !reflect.DeepEqual(got, want) {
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

// TestStaffReadLogsNoTokens kiểm log BFF không chứa access token hay
// refresh token dù đọc thành công hay bị từ chối.
func TestStaffReadLogsNoTokens(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	setStaffReadHandlers(e, &staffCapture{})
	cookie := withCookie(e.cookie(t, freshData()))
	for _, tc := range []struct{ path string }{
		{"/api/staff"},
		{"/api/staff/" + staffAnhID},
	} {
		res := e.do(t, "GET", tc.path, "", cookie)
		_ = readBody(t, res)
	}
	e.f.set("GET /staff", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusForbidden, "forbidden")
	})
	res := e.do(t, "GET", "/api/staff", "", cookie)
	_ = readBody(t, res)

	out := logs.String()
	for _, secret := range []string{accessTok, refreshTok} {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa token %q: %s", secret, out)
		}
	}
}
