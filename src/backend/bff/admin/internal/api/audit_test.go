package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const (
	// auditLockedID là id dòng nhật ký khóa nhân viên Ánh identity giả trả về.
	auditLockedID = "0193e5a0-0000-7000-8000-000000000101"
	// auditFailedID là id dòng nhật ký đăng nhập thất bại của Đức identity giả trả về.
	auditFailedID = "0193e5a0-0000-7000-8000-000000000102"
	// auditActorID là id tài khoản thực hiện bộ lọc mà test gửi.
	auditActorID = "0193e5a0-0000-7000-8000-000000000103"
	// auditSubjectID là id tài khoản bị tác động mà test gửi khi lọc.
	auditSubjectID = "0193e5a0-0000-7000-8000-000000000104"
)

// auditIdentityListJSON là body GET /audit của identity giả: hai dòng nhật
// ký, dòng khóa Ánh do Chủ shop thực hiện với before/after hai phần tử,
// dòng đăng nhập thất bại của Đức không có người thực hiện.
const auditIdentityListJSON = `{"items":[` +
	`{"id":"` + auditLockedID + `","at":"2026-12-22T10:00:00Z","actorName":"Chủ shop","action":"staff_locked","targetName":"Ánh","before":["active","version 7"],"after":["locked","version 8"]},` +
	`{"id":"` + auditFailedID + `","at":"2026-12-22T09:00:00Z","action":"login_failed","targetName":"Đức","before":[],"after":[]}` +
	`],"total":2,"pageSize":20}`

// auditEntryJSON là hình dạng một dòng nhật ký trên đường truyền để so cả
// nội dung; ActorName là con trỏ để phân biệt vắng mặt với chuỗi rỗng.
type auditEntryJSON struct {
	ID         string   `json:"id"`
	At         string   `json:"at"`
	ActorName  *string  `json:"actorName"`
	Action     string   `json:"action"`
	TargetName string   `json:"targetName"`
	Before     []string `json:"before"`
	After      []string `json:"after"`
}

// auditListJSON là hình dạng một trang nhật ký trên đường truyền.
type auditListJSON struct {
	Items    []auditEntryJSON `json:"items"`
	Total    int              `json:"total"`
	PageSize int              `json:"pageSize"`
}

// wantAuditList là trang nhật ký kỳ vọng BFF chuyển nguyên về trình duyệt.
var wantAuditList = auditListJSON{
	Items: []auditEntryJSON{
		{
			ID: auditLockedID, At: "2026-12-22T10:00:00Z", ActorName: ptr("Chủ shop"),
			Action: "staff_locked", TargetName: "Ánh",
			Before: []string{"active", "version 7"}, After: []string{"locked", "version 8"},
		},
		{
			ID: auditFailedID, At: "2026-12-22T09:00:00Z",
			Action: "login_failed", TargetName: "Đức",
			Before: []string{}, After: []string{},
		},
	},
	Total: 2, PageSize: 20,
}

// auditCapture ghi lại request identity nhận được để test khẳng định BFF
// gửi đúng bearer của phiên và đúng mọi tham số lọc trình duyệt gửi.
type auditCapture struct {
	auth  string
	query url.Values
}

// setAuditHandler đặt route GET /audit của identity giả dùng bộ ghi bắt;
// bearer lạ bị trả 401 unauthorized như identity thật.
func setAuditHandler(e *testEnv, c *auditCapture) {
	e.f.set("GET /audit", func(w http.ResponseWriter, r *http.Request) {
		c.auth = r.Header.Get("Authorization")
		c.query = r.URL.Query()
		if c.auth != "Bearer "+accessTok && c.auth != "Bearer AT-new" {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, auditIdentityListJSON)
	})
}

// decodeAuditList đọc body trang nhật ký BFF trả về.
func decodeAuditList(t *testing.T, body string) auditListJSON {
	t.Helper()
	var out auditListJSON
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return out
}

// wantAuditQuery kiểm bộ lọc identity nhận được đúng từng tham số đã gửi.
func wantAuditQuery(t *testing.T, got url.Values, want url.Values) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("tham số tới identity = %v, muốn %v", got, want)
	}
	for k, vals := range want {
		if g := got[k]; !reflect.DeepEqual(g, vals) {
			t.Errorf("tham số %q tới identity = %v, muốn %v (toàn bộ %v)", k, g, vals, got)
		}
	}
}

// TestAuditForwardsData kiểm trang nhật ký được chuyển nguyên về trình
// duyệt và cả sáu tham số lọc (page, actorId, subjectId, action, from,
// to) tới được identity nguyên giá trị.
func TestAuditForwardsData(t *testing.T) {
	e := newEnv(t)
	c := &auditCapture{}
	setAuditHandler(e, c)
	path := "/api/audit?page=2" +
		"&actorId=" + auditActorID +
		"&subjectId=" + auditSubjectID +
		"&action=staff_locked" +
		"&from=2026-12-22T09:00:00Z" +
		"&to=2026-12-22T11:00:00Z"
	res := e.do(t, "GET", path, "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, muốn application/json", ct)
	}
	if got := decodeAuditList(t, body); !reflect.DeepEqual(got, wantAuditList) {
		t.Errorf("list = %+v, muốn %+v", got, wantAuditList)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if c.auth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.auth)
	}
	wantAuditQuery(t, c.query, url.Values{
		"page":      {"2"},
		"actorId":   {auditActorID},
		"subjectId": {auditSubjectID},
		"action":    {"staff_locked"},
		"from":      {"2026-12-22T09:00:00Z"},
		"to":        {"2026-12-22T11:00:00Z"},
	})
	if n := e.f.count("GET /audit"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestAuditForwardsBareRequest kiểm gọi không kèm tham số lọc: identity
// nhận query rỗng, không tự thêm page hay mốc thời gian nào.
func TestAuditForwardsBareRequest(t *testing.T) {
	e := newEnv(t)
	c := &auditCapture{}
	setAuditHandler(e, c)
	res := e.do(t, "GET", "/api/audit", "", withCookie(e.cookie(t, freshData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got := decodeAuditList(t, body); !reflect.DeepEqual(got, wantAuditList) {
		t.Errorf("list = %+v, muốn %+v", got, wantAuditList)
	}
	assertNoTokens(t, res, body)
	wantNoSetCookie(t, res)
	if len(c.query) != 0 {
		t.Errorf("tham số tới identity = %v, muốn rỗng", c.query)
	}
	if c.auth != "Bearer "+accessTok {
		t.Errorf("Authorization tới identity = %q, muốn access token của phiên", c.auth)
	}
}

// TestAuditForbiddenKeepsCode kiểm identity trả 403 forbidden hoặc
// mfa_required thì BFF giữ nguyên status và mã, không đụng cookie.
func TestAuditForbiddenKeepsCode(t *testing.T) {
	cases := []struct {
		name string
		code string
	}{
		{"thiếu quyền", "forbidden"},
		{"chưa qua MFA", "mfa_required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.f.set("GET /audit", func(w http.ResponseWriter, _ *http.Request) {
				problem(w, http.StatusForbidden, tc.code)
			})
			res := e.do(t, "GET", "/api/audit", "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusForbidden, tc.code)
			wantNoSetCookie(t, res)
			if n := e.f.count("GET /audit"); n != 1 {
				t.Errorf("gọi identity %d lần, muốn 1 (403 vẫn tới identity)", n)
			}
		})
	}
}

// TestAuditRequiresSession kiểm thiếu phiên: 401 session_expired, không
// gọi identity.
func TestAuditRequiresSession(t *testing.T) {
	e := newEnv(t)
	setAuditHandler(e, &auditCapture{})
	res := e.do(t, "GET", "/api/audit", "", nil)
	wantProblem(t, res, http.StatusUnauthorized, "session_expired")
	wantNoSetCookie(t, res)
	if n := e.f.count("GET /audit"); n != 0 {
		t.Errorf("gọi identity %d lần khi thiếu phiên", n)
	}
}

// TestAuditIdentityDownIsUnavailable kiểm identity không liên lạc được:
// 503 service_unavailable, giữ nguyên cookie.
func TestAuditIdentityDownIsUnavailable(t *testing.T) {
	e := newEnv(t)
	setAuditHandler(e, &auditCapture{})
	e.f.srv.Close()
	res := e.do(t, "GET", "/api/audit", "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	wantNoSetCookie(t, res)
}

// TestAuditBadJSONIsUnavailable kiểm identity trả 200 với body không phải
// JSON thì BFF trả 503 service_unavailable và không đụng cookie.
func TestAuditBadJSONIsUnavailable(t *testing.T) {
	e := newEnv(t)
	e.f.set("GET /audit", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("không phải json"))
	})
	res := e.do(t, "GET", "/api/audit", "", withCookie(e.cookie(t, freshData())))
	wantProblem(t, res, http.StatusServiceUnavailable, "service_unavailable")
	wantNoSetCookie(t, res)
	if n := e.f.count("GET /audit"); n != 1 {
		t.Errorf("gọi identity %d lần, muốn 1", n)
	}
}

// TestAuditInvalidParamsIs400 kiểm từng tham số sai đều bị bộ kiểm hợp
// đồng chặn 400 invalid_request trước handler: không gọi identity và
// không đụng cookie.
func TestAuditInvalidParamsIs400(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"page bằng không", "/api/audit?page=0"},
		{"page âm", "/api/audit?page=-1"},
		{"page không phải số", "/api/audit?page=abc"},
		{"actorId không phải UUID", "/api/audit?actorId=khong-phai-uuid"},
		{"subjectId không phải UUID", "/api/audit?subjectId=khong-phai-uuid"},
		{"action hoa thường", "/api/audit?action=StaffLocked"},
		{"action byte NUL", "/api/audit?action=%00"},
		{"from sai định dạng", "/api/audit?from=khong-phai-thoi-gian"},
		{"from chỉ ngày", "/api/audit?from=2026-12-22"},
		{"to sai định dạng", "/api/audit?to=2026-13-40T99:99:99Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			setAuditHandler(e, &auditCapture{})
			res := e.do(t, "GET", tc.path, "", withCookie(e.cookie(t, freshData())))
			wantProblem(t, res, http.StatusBadRequest, "invalid_request")
			wantNoSetCookie(t, res)
			if n := e.f.count("GET /audit"); n != 0 {
				t.Errorf("gọi identity %d lần khi tham số hỏng", n)
			}
		})
	}
}

// TestAuditRefreshedSessionUsesNewToken kiểm phiên sắp hết hạn khi đọc
// nhật ký: identity nhận bearer đã làm mới và cookie mới được ghi.
func TestAuditRefreshedSessionUsesNewToken(t *testing.T) {
	e := newEnv(t)
	c := &auditCapture{}
	setAuditHandler(e, c)
	res := e.do(t, "GET", "/api/audit", "", withCookie(e.cookie(t, staleData())))
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	if got := decodeAuditList(t, body); !reflect.DeepEqual(got, wantAuditList) {
		t.Errorf("list = %+v, muốn %+v", got, wantAuditList)
	}
	if c.auth != "Bearer AT-new" {
		t.Errorf("Authorization tới identity = %q, muốn token đã làm mới", c.auth)
	}
	if e.f.count("POST /auth/refresh") != 1 {
		t.Errorf("refresh gọi %d lần, muốn 1", e.f.count("POST /auth/refresh"))
	}
	assertNewSessionCookie(t, e.codec, res)
}

// TestAuditLogsNoTokens kiểm log BFF không chứa access token hay refresh
// token dù đọc thành công hay bị từ chối.
func TestAuditLogsNoTokens(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newEnv(t)
	setAuditHandler(e, &auditCapture{})
	cookie := withCookie(e.cookie(t, freshData()))
	res := e.do(t, "GET", "/api/audit", "", cookie)
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	e.f.set("GET /audit", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusForbidden, "forbidden")
	})
	res = e.do(t, "GET", "/api/audit", "", cookie)
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()

	out := logs.String()
	for _, secret := range []string{accessTok, refreshTok} {
		if strings.Contains(out, secret) {
			t.Errorf("log chứa token %q: %s", secret, out)
		}
	}
}
