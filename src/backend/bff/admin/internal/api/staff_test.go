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
	staffAnhID     = "0193e5a0-0000-7000-8000-000000000002"
	staffDucID     = "0193e5a0-0000-7000-8000-000000000003"
	staffUnknownID = "0193e5a0-0000-7000-8000-000000000099"
	staffToken     = "tok-kich-hoat-anh-123"
	staffNewID     = "0193e5a0-0000-7000-8000-000000000004"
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

// staffWriteCase mô tả một thao tác ghi nhân viên dùng chung cho các bảng test.
type staffWriteCase struct {
	name, method, path, body, route string
}

// staffWriteCases là năm thao tác ghi nhân viên với route identity tương ứng.
var staffWriteCases = []staffWriteCase{
	{"tạo", "POST", "/api/staff", createStaffJSON, "POST /staff"},
	{"gán", "PUT", "/api/staff/" + staffDucID + "/assignments", changeAssignmentsJSON, "PUT /staff/" + staffDucID + "/assignments"},
	{"khóa", "POST", "/api/staff/" + staffAnhID + "/lock", "", "POST /staff/" + staffAnhID + "/lock"},
	{"mở khóa", "POST", "/api/staff/" + staffDucID + "/unlock", "", "POST /staff/" + staffDucID + "/unlock"},
	{"cấp lại link", "POST", "/api/staff/" + staffAnhID + "/activation-link", "", "POST /staff/" + staffAnhID + "/activation-link"},
}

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

// staffWriteCapture ghi lại request identity nhận được để test khẳng định
// BFF gửi đúng bearer của phiên, đúng id và đúng body trình duyệt gửi.
type staffWriteCapture struct {
	createAuth string
	createBody identity.CreateStaffRequest
	assignAuth string
	assignID   string
	assignBody identity.ChangeAssignmentsRequest
	lockAuth   string
	lockID     string
	unlockAuth string
	unlockID   string
	linkAuth   string
	linkID     string
	keys       map[string]string
}

// wantActivationURL là link kích hoạt kỳ vọng `<ADMIN_ORIGIN>/activate#token=<token>`.
func wantActivationURL(token string) string {
	return testOrigin + "/activate#token=" + token
}

// createStaffJSON là body trình duyệt gửi khi tạo nhân viên Ánh: tên có dấu
// tiếng Việt và hai phân công giới hạn theo kho và theo farm, để test so
// cả nội dung BFF chuyển tới identity, không chỉ đếm phần tử.
const createStaffJSON = `{"displayName":"Ánh","email":"anh@minibox.vn","assignments":[{"roleCode":"warehouse","farms":[],"warehouses":["kho-hn","kho-hcm"]},{"roleCode":"technical","farms":["farm-01"],"warehouses":[]}]}`

// changeAssignmentsJSON là body trình duyệt gửi khi gán lại phân công cho
// Đức kèm version đã đọc là 3.
const changeAssignmentsJSON = `{"version":3,"assignments":[{"roleCode":"warehouse","farms":[],"warehouses":["kho-hn","kho-hcm"]},{"roleCode":"production","farms":["farm-01","farm-02"],"warehouses":[]}]}`

// setStaffWriteHandlers đặt năm route ghi nhân viên của identity giả dùng
// chung bộ ghi bắt; bearer lạ bị trả 401 unauthorized như identity thật.
func setStaffWriteHandlers(e *testEnv, c *staffWriteCapture) {
	if c.keys == nil {
		c.keys = map[string]string{}
	}
	checkAuth := func(r *http.Request) bool {
		auth := r.Header.Get("Authorization")
		return auth == "Bearer "+accessTok || auth == "Bearer AT-new"
	}
	recordKey := func(r *http.Request) { c.keys[r.Method+" "+r.URL.Path] = r.Header.Get("Idempotency-Key") }
	e.f.set("POST /staff", func(w http.ResponseWriter, r *http.Request) {
		recordKey(r)
		c.createAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&c.createBody)
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"id":%q,"activationToken":%q}`, staffNewID, staffToken)
	})
	e.f.set("PUT /staff/"+staffDucID+"/assignments", func(w http.ResponseWriter, r *http.Request) {
		recordKey(r)
		c.assignAuth = r.Header.Get("Authorization")
		parts := strings.Split(r.URL.Path, "/")
		c.assignID = parts[2]
		_ = json.NewDecoder(r.Body).Decode(&c.assignBody)
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	e.f.set("POST /staff/"+staffAnhID+"/lock", func(w http.ResponseWriter, r *http.Request) {
		recordKey(r)
		c.lockAuth = r.Header.Get("Authorization")
		c.lockID = strings.Split(r.URL.Path, "/")[2]
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	e.f.set("POST /staff/"+staffDucID+"/unlock", func(w http.ResponseWriter, r *http.Request) {
		recordKey(r)
		c.unlockAuth = r.Header.Get("Authorization")
		c.unlockID = strings.Split(r.URL.Path, "/")[2]
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	e.f.set("POST /staff/"+staffAnhID+"/activation-link", func(w http.ResponseWriter, r *http.Request) {
		recordKey(r)
		c.linkAuth = r.Header.Get("Authorization")
		c.linkID = strings.Split(r.URL.Path, "/")[2]
		if !checkAuth(r) {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"activationToken":%q}`, staffToken)
	})
}

// wantCreateBody là body tạo nhân viên BFF phải chuyển nguyên tới identity
// khi trình duyệt gửi createStaffJSON.
func wantCreateBody() identity.CreateStaffRequest {
	farms := []string{"farm-01"}
	warehouses := []string{"kho-hn", "kho-hcm"}
	empty := []string{}
	return identity.CreateStaffRequest{
		DisplayName: "Ánh",
		Email:       "anh@minibox.vn",
		Assignments: &[]identity.AssignmentInput{
			{RoleCode: "warehouse", Farms: &empty, Warehouses: &warehouses},
			{RoleCode: "technical", Farms: &farms, Warehouses: &[]string{}},
		},
	}
}

// wantAssignBody là body phân công BFF phải chuyển nguyên tới identity khi
// trình duyệt gửi changeAssignmentsJSON.
func wantAssignBody() identity.ChangeAssignmentsRequest {
	farms := []string{"farm-01", "farm-02"}
	warehouses := []string{"kho-hn", "kho-hcm"}
	return identity.ChangeAssignmentsRequest{
		Version: 3,
		Assignments: []identity.AssignmentInput{
			{RoleCode: "warehouse", Farms: &[]string{}, Warehouses: &warehouses},
			{RoleCode: "production", Farms: &farms, Warehouses: &[]string{}},
		},
	}
}

// TestStaffWriteCreateForwardsData kiểm tạo nhân viên: BFF chuyển nguyên
// tên Ánh và hai phân công giới hạn tới identity, trả 201 gồm id và
// activationUrl đúng dạng `<ADMIN_ORIGIN>/activate#token=<token>`, kèm
// bearer của phiên, không đụng cookie và không lộ token phiên.
func TestStaffWriteCreateForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "POST", "/api/staff", createStaffJSON, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", ct)
	}
	var out struct {
		ID            string `json:"id"`
		ActivationURL string `json:"activationUrl"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if out.ID != staffNewID {
		t.Errorf("id = %q, muốn %s", out.ID, staffNewID)
	}
	if want := wantActivationURL(staffToken); out.ActivationURL != want {
		t.Errorf("activationUrl = %q, muốn %q", out.ActivationURL, want)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.createAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.createAuth)
	}
	if got, want := c.createBody, wantCreateBody(); !reflect.DeepEqual(got, want) {
		t.Errorf("body tới identity = %+v, muốn %+v", got, want)
	}
	if n := e.f.count("POST /staff"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteCreateNoAssignmentsKeepsNil kiểm tạo nhân viên Ánh không
// gửi assignments: identity nhận Assignments vẫn nil, trả 201 gồm id đã tạo
// và activationUrl đúng dạng.
func TestStaffWriteCreateNoAssignmentsKeepsNil(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "POST", "/api/staff", `{"displayName":"Ánh","email":"anh@minibox.vn"}`, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var out struct {
		ID            string `json:"id"`
		ActivationURL string `json:"activationUrl"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if out.ID != staffNewID {
		t.Errorf("id = %q, muốn %s", out.ID, staffNewID)
	}
	if want := wantActivationURL(staffToken); out.ActivationURL != want {
		t.Errorf("activationUrl = %q, muốn %q", out.ActivationURL, want)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.createBody.Assignments != nil {
		t.Errorf("identity nhận Assignments = %+v, muốn nil khi trình duyệt không gửi", c.createBody.Assignments)
	}
	if c.createBody.DisplayName != "Ánh" || c.createBody.Email != "anh@minibox.vn" {
		t.Errorf("identity nhận displayName=%q email=%q, muốn Ánh/anh@minibox.vn", c.createBody.DisplayName, c.createBody.Email)
	}
	if n := e.f.count("POST /staff"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteCreateAssignmentNoScopeKeepsNil kiểm tạo nhân viên với
// một phân công chỉ có roleCode: Farms và Warehouses tới identity vẫn nil.
func TestStaffWriteCreateAssignmentNoScopeKeepsNil(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "POST", "/api/staff", `{"displayName":"Ánh","email":"anh@minibox.vn","assignments":[{"roleCode":"warehouse"}]}`, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	wantNoSetCookie(t, res)
	if c.createBody.Assignments == nil || len(*c.createBody.Assignments) != 1 {
		t.Fatalf("identity nhận Assignments = %+v, muốn một phân công", c.createBody.Assignments)
	}
	got := (*c.createBody.Assignments)[0]
	if got.RoleCode != "warehouse" {
		t.Errorf("roleCode = %q, muốn warehouse", got.RoleCode)
	}
	if got.Farms != nil {
		t.Errorf("Farms = %v, muốn nil khi trình duyệt không gửi", *got.Farms)
	}
	if got.Warehouses != nil {
		t.Errorf("Warehouses = %v, muốn nil khi trình duyệt không gửi", *got.Warehouses)
	}
	if n := e.f.count("POST /staff"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteAssignmentsForwardsData kiểm gán lại phân công cho Đức:
// BFF chuyển nguyên version và hai phân công giới hạn tới identity kèm
// đúng id, trả 204 không body và không đụng cookie.
func TestStaffWriteAssignmentsForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "PUT", "/api/staff/"+staffDucID+"/assignments", changeAssignmentsJSON, withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if body != "" {
		t.Errorf("body = %q, muốn rỗng", body)
	}
	wantNoSetCookie(t, res)
	if c.assignAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.assignAuth)
	}
	if c.assignID != staffDucID {
		t.Errorf("identity nhận id %q, muốn %s", c.assignID, staffDucID)
	}
	if got, want := c.assignBody, wantAssignBody(); !reflect.DeepEqual(got, want) {
		t.Errorf("body tới identity = %+v, muốn %+v", got, want)
	}
	if n := e.f.count("PUT /staff/" + staffDucID + "/assignments"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteLockUnlockForwardsData kiểm khóa Ánh và mở khóa Đức: identity
// nhận đúng bearer và id, trả 204 không body, không đụng cookie.
func TestStaffWriteLockUnlockForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	cookie := withCookie(e.cookie(t, freshData()))
	res := e.do(t, "POST", "/api/staff/"+staffAnhID+"/lock", "", cookie)
	body := readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("lock: status = %d; body %s", res.StatusCode, body)
	}
	if body != "" {
		t.Errorf("lock body = %q, muốn rỗng", body)
	}
	wantNoSetCookie(t, res)
	if c.lockAuth != "Bearer "+accessTok {
		t.Errorf("lock Authorization = %q, muốn access token của phiên", c.lockAuth)
	}
	if c.lockID != staffAnhID {
		t.Errorf("lock identity nhận id %q, muốn %s", c.lockID, staffAnhID)
	}
	res = e.do(t, "POST", "/api/staff/"+staffDucID+"/unlock", "", withCookie(e.cookie(t, freshData())))
	body = readBody(t, res)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("unlock: status = %d; body %s", res.StatusCode, body)
	}
	if body != "" {
		t.Errorf("unlock body = %q, muốn rỗng", body)
	}
	wantNoSetCookie(t, res)
	if c.unlockAuth != "Bearer "+accessTok {
		t.Errorf("unlock Authorization = %q, muốn access token của phiên", c.unlockAuth)
	}
	if c.unlockID != staffDucID {
		t.Errorf("unlock identity nhận id %q, muốn %s", c.unlockID, staffDucID)
	}
	if n := e.f.count("POST /staff/" + staffAnhID + "/lock"); n != 1 {
		t.Errorf("lock gọi identity %d lần, muốn 1", n)
	}
	if n := e.f.count("POST /staff/" + staffDucID + "/unlock"); n != 1 {
		t.Errorf("unlock gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteActivationLinkForwardsData kiểm cấp lại link cho Ánh: trả
// 200 gồm activationUrl đúng dạng, kèm bearer và id, không đụng cookie.
func TestStaffWriteActivationLinkForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "POST", "/api/staff/"+staffAnhID+"/activation-link", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", ct)
	}
	var out struct {
		ActivationURL string `json:"activationUrl"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if want := wantActivationURL(staffToken); out.ActivationURL != want {
		t.Errorf("activationUrl = %q, muốn %q", out.ActivationURL, want)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.linkAuth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.linkAuth)
	}
	if c.linkID != staffAnhID {
		t.Errorf("identity nhận id %q, muốn %s", c.linkID, staffAnhID)
	}
	if n := e.f.count("POST /staff/" + staffAnhID + "/activation-link"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestStaffWriteStepUpKeepsCookie kiểm cả năm thao tác ghi khi identity trả
// 401 step_up_required thì giữ nguyên status và mã, không đụng cookie,
// identity vẫn được gọi một lần.
func TestStaffWriteStepUpKeepsCookie(t *testing.T) {
	cases := staffWriteCases
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusUnauthorized, "step_up_required")
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusUnauthorized, "step_up_required")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1 (step_up_required vẫn tới identity)", n)
			}
		})
	}
}

// TestStaffWriteForbiddenKeepsCode kiểm thiếu quyền ở cả năm thao tác ghi:
// identity trả 403 forbidden thì BFF giữ nguyên mã và không đụng cookie.
func TestStaffWriteForbiddenKeepsCode(t *testing.T) {
	cases := staffWriteCases
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusForbidden, "forbidden")
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusForbidden, "forbidden")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestStaffWriteConflictKeepsCode kiểm xung đột version khi gán phân công
// và khóa chủ shop cuối cùng: cả hai giữ nguyên 409 và mã, không đụng cookie.
func TestStaffWriteConflictKeepsCode(t *testing.T) {
	cases := []struct {
		name, method, path, body, route, code string
	}{
		{"gán version cũ", "PUT", "/api/staff/" + staffDucID + "/assignments", changeAssignmentsJSON, "PUT /staff/" + staffDucID + "/assignments", "conflict"},
		{"khóa chủ shop cuối", "POST", "/api/staff/" + staffDucID + "/lock", "", "POST /staff/" + staffDucID + "/lock", "last_owner"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusConflict, tc.code)
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusConflict, tc.code)
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestStaffWriteNotFoundKeepsCode kiểm id lạ ở cả bốn thao tác theo id:
// identity trả 404 not_found thì được giữ nguyên và không đụng cookie.
func TestStaffWriteNotFoundKeepsCode(t *testing.T) {
	cases := []struct {
		name, method, path, body, route string
	}{
		{"gán", "PUT", "/api/staff/" + staffUnknownID + "/assignments", changeAssignmentsJSON, "PUT /staff/" + staffUnknownID + "/assignments"},
		{"khóa", "POST", "/api/staff/" + staffUnknownID + "/lock", "", "POST /staff/" + staffUnknownID + "/lock"},
		{"mở khóa", "POST", "/api/staff/" + staffUnknownID + "/unlock", "", "POST /staff/" + staffUnknownID + "/unlock"},
		{"cấp lại link", "POST", "/api/staff/" + staffUnknownID + "/activation-link", "", "POST /staff/" + staffUnknownID + "/activation-link"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusNotFound, "not_found")
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusNotFound, "not_found")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestStaffWriteInvalidIDIs400 kiểm id không phải UUID ở cả bốn thao tác
// theo id bị bộ kiểm hợp đồng chặn 400 invalid_request trước handler và identity.
func TestStaffWriteInvalidIDIs400(t *testing.T) {
	cases := []struct {
		name, method, path, body string
	}{
		{"gán", "PUT", "/api/staff/khong-phai-uuid/assignments", changeAssignmentsJSON},
		{"khóa", "POST", "/api/staff/khong-phai-uuid/lock", ""},
		{"mở khóa", "POST", "/api/staff/khong-phai-uuid/unlock", ""},
		{"cấp lại link", "POST", "/api/staff/khong-phai-uuid/activation-link", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.total(); n != 0 {
				t.Errorf("gọi identity %d lần khi id hỏng", n)
			}
		})
	}
}

// TestStaffWriteRequiresSession kiểm thiếu phiên ở cả năm thao tác ghi:
// 401 session_expired, không gọi identity.
func TestStaffWriteRequiresSession(t *testing.T) {
	cases := staffWriteCases
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, nil)
			wantProblem(t, res, http.StatusUnauthorized, "session_expired")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu phiên", n)
			}
		})
	}
}

// TestStaffWriteMissingOriginIs403 kiểm cả năm thao tác ghi thiếu Origin bị
// chặn 403 origin_rejected trước handler và identity, không đụng cookie.
func TestStaffWriteMissingOriginIs403(t *testing.T) {
	cases := staffWriteCases
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, func(r *http.Request) {
				r.Header.Del("Origin")
				r.AddCookie(e.cookie(t, freshData()))
			})
			wantProblem(t, res, http.StatusForbidden, "origin_rejected")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi thiếu Origin", n)
			}
		})
	}
}

// TestStaffWriteIdentityDownIsUnavailable kiểm identity không liên lạc
// được ở cả năm thao tác ghi: 503 service_unavailable, giữ nguyên cookie.
func TestStaffWriteIdentityDownIsUnavailable(t *testing.T) {
	cases := staffWriteCases
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.srv.Close()
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
		})
	}
}

// TestStaffWriteBadJSONIsUnavailable kiểm identity trả 201 với body không
// phải JSON khi tạo hoặc 200 khi cấp lại link thì BFF trả 503
// service_unavailable và không đụng cookie.
func TestStaffWriteBadJSONIsUnavailable(t *testing.T) {
	cases := []struct {
		name, method, path, body, route string
	}{
		{"tạo", "POST", "/api/staff", createStaffJSON, "POST /staff"},
		{"cấp lại link", "POST", "/api/staff/" + staffAnhID + "/activation-link", "", "POST /staff/" + staffAnhID + "/activation-link"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.route == "POST /staff" {
					w.WriteHeader(http.StatusCreated)
				}
				_, _ = w.Write([]byte("không phải json"))
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestStaffWriteInvalidBody kiểm body tạo nhân viên Ánh và gán phân công
// Đức thiếu trường, thừa trường, rỗng hoặc quá dài bị bộ kiểm hợp đồng chặn
// 400 invalid_request mà không gọi identity và không đụng cookie.
func TestStaffWriteInvalidBody(t *testing.T) {
	long := strings.Repeat("x", 1025)
	cases := []struct {
		name, method, path, body, route string
	}{
		{"tạo thiếu displayName", "POST", "/api/staff", `{"email":"anh@minibox.vn"}`, "POST /staff"},
		{"tạo thiếu email", "POST", "/api/staff", `{"displayName":"Ánh"}`, "POST /staff"},
		{"tạo trường lạ", "POST", "/api/staff", `{"displayName":"Ánh","email":"anh@minibox.vn","x":1}`, "POST /staff"},
		{"tạo email rỗng", "POST", "/api/staff", `{"displayName":"Ánh","email":""}`, "POST /staff"},
		{"tạo displayName 1025 ký tự", "POST", "/api/staff", fmt.Sprintf(`{"displayName":%q,"email":"anh@minibox.vn"}`, long), "POST /staff"},
		{"tạo email 255 ký tự", "POST", "/api/staff", fmt.Sprintf(`{"displayName":"Ánh","email":%q}`, strings.Repeat("a", 255)), "POST /staff"},
		{"tạo roleCode rỗng", "POST", "/api/staff", `{"displayName":"Ánh","email":"anh@minibox.vn","assignments":[{"roleCode":""}]}`, "POST /staff"},
		{"gán thiếu version", "PUT", "/api/staff/" + staffDucID + "/assignments", `{"assignments":[]}`, "PUT /staff/" + staffDucID + "/assignments"},
		{"gán thiếu assignments", "PUT", "/api/staff/" + staffDucID + "/assignments", `{"version":3}`, "PUT /staff/" + staffDucID + "/assignments"},
		{"gán trường lạ", "PUT", "/api/staff/" + staffDucID + "/assignments", `{"version":3,"assignments":[],"x":1}`, "PUT /staff/" + staffDucID + "/assignments"},
		{"gán roleCode rỗng", "PUT", "/api/staff/" + staffDucID + "/assignments", `{"version":3,"assignments":[{"roleCode":""}]}`, "PUT /staff/" + staffDucID + "/assignments"},
		{"gán version dấu chấm", "PUT", "/api/staff/" + staffDucID + "/assignments", `{"version":3.0,"assignments":[]}`, "PUT /staff/" + staffDucID + "/assignments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi body hỏng", n)
			}
		})
	}
}

// TestStaffWriteRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn khi
// tạo nhân viên: identity nhận bearer đã làm mới và cookie mới được ghi.
func TestStaffWriteRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	res := e.do(t, "POST", "/api/staff", createStaffJSON, withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var out struct {
		ID            string `json:"id"`
		ActivationURL string `json:"activationUrl"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if want := wantActivationURL(staffToken); out.ActivationURL != want {
		t.Errorf("activationUrl = %q, muốn %q", out.ActivationURL, want)
	}
	if c.createAuth != "Bearer AT-new" {
		t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", c.createAuth)
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
	}
	assertNewSessionCookie(t, e.codec, res)
}

// TestStaffWriteLogsNoLink kiểm log BFF không chứa link kích hoạt, token
// kích hoạt hay token phiên dù ghi thành công hay bị từ chối.
func TestStaffWriteLogsNoLink(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	c := &staffWriteCapture{}
	setStaffWriteHandlers(e, c)
	cookie := withCookie(e.cookie(t, freshData()))
	for _, tc := range staffWriteCases {
		res := e.do(t, tc.method, tc.path, tc.body, cookie)
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	e.f.set("POST /staff", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusUnauthorized, "step_up_required")
	})
	res := e.do(t, "POST", "/api/staff", createStaffJSON, cookie)
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()

	out := logs.String()
	for _, secret := range []string{wantActivationURL(staffToken), staffToken, accessTok, refreshTok, createStaffJSON, changeAssignmentsJSON} {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa %q: %s", secret, out)
		}
	}
}

// staffBrowserKey là khóa chống trùng trình duyệt gửi cho năm thao tác ghi
// nhân viên; dạng UUID bất kỳ, không cần v4 vì BFF chuyển tiếp nguyên.
const staffBrowserKey = "0193e5a0-0000-7000-8000-0000000000b1"

// withIdempotencyKey đặt header Idempotency-Key trên request tới BFF.
func withIdempotencyKey(key string, c *http.Cookie) func(*http.Request) {
	return func(r *http.Request) {
		r.Header.Set("Idempotency-Key", key)
		r.AddCookie(c)
	}
}

// withTwoIdempotencyKeys đặt hai dòng header Idempotency-Key hợp lệ trên
// request tới BFF.
func withTwoIdempotencyKeys(first, second string, c *http.Cookie) func(*http.Request) {
	return func(r *http.Request) {
		r.Header.Add("Idempotency-Key", first)
		r.Header.Add("Idempotency-Key", second)
		r.AddCookie(c)
	}
}

// TestStaffWriteForwardsBrowserKey kiểm năm thao tác ghi nhân viên: trình
// duyệt gửi khóa cho trước thì identity nhận đúng khóa đó. Ca không gửi
// khóa đã có TestIdempotencyKeySentToIdentity kiểm đủ sáu route.
func TestStaffWriteForwardsBrowserKey(t *testing.T) {
	for _, tc := range staffWriteCases {
		t.Run(tc.name+" khóa của trình duyệt", func(t *testing.T) {
			e := newEnv(t)
			c := &staffWriteCapture{}
			setStaffWriteHandlers(e, c)
			res := e.do(t, tc.method, tc.path, tc.body, withIdempotencyKey(staffBrowserKey, e.cookie(t, freshData())))
			body := readBody(t, res)
			if res.StatusCode >= 300 {
				t.Fatalf("status = %d; body %s", res.StatusCode, body)
			}
			if got := c.keys[tc.route]; got != staffBrowserKey {
				t.Errorf("identity nhận Idempotency-Key = %q, muốn khóa của trình duyệt %q", got, staffBrowserKey)
			}
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1", n)
			}
		})
	}
}

// TestStaffWriteInvalidBrowserKeyIs400 kiểm năm thao tác ghi nhân viên: khóa
// `abc` bị bộ kiểm hợp đồng chặn 400 invalid_request trước handler, identity
// không bị gọi và cookie không bị đụng.
func TestStaffWriteInvalidBrowserKeyIs400(t *testing.T) {
	for _, tc := range staffWriteCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			res := e.do(t, tc.method, tc.path, tc.body, withIdempotencyKey("abc", e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 0 {
				t.Errorf("gọi identity %d lần khi khóa hỏng", n)
			}
		})
	}
	t.Run("hai dòng header", func(t *testing.T) {
		for _, tc := range staffWriteCases {
			t.Run(tc.name, func(t *testing.T) {
				e := newEnv(t)
				setStaffWriteHandlers(e, &staffWriteCapture{})
				res := e.do(t, tc.method, tc.path, tc.body, withTwoIdempotencyKeys(staffBrowserKey, staffBrowserKey, e.cookie(t, freshData())))
				wantProblem(t, res, http.StatusBadRequest, "invalid_request")
				wantNoSetCookie(t, res)
				if n := e.f.count(tc.route); n != 0 {
					t.Errorf("gọi identity %d lần khi có hai dòng header", n)
				}
			})
		}
	})
}

// TestStaffWriteWithheldKeepsCode kiểm tạo nhân viên và cấp lại link khi
// identity trả 409 idempotency_result_withheld thì BFF giữ nguyên status và
// mã, không đụng cookie, identity vẫn được gọi một lần.
func TestStaffWriteWithheldKeepsCode(t *testing.T) {
	for _, tc := range []staffWriteCase{staffWriteCases[0], staffWriteCases[4]} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setStaffWriteHandlers(e, &staffWriteCapture{})
			e.f.set(tc.route, func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusConflict, "idempotency_result_withheld")
			})
			res := e.do(t, tc.method, tc.path, tc.body, withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusConflict, "idempotency_result_withheld")
			wantNoSetCookie(t, res)
			if n := e.f.count(tc.route); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1 (409 withheld vẫn tới identity)", n)
			}
		})
	}
}
