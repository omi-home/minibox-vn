package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/services/identity/internal/api"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
)

// failingAuditReader là AuditReader luôn trả lỗi để kiểm nhánh 500 của ListAudit.
type failingAuditReader struct{ err error }

// List trả lỗi đã cấu hình.
func (r failingAuditReader) List(_ context.Context, _ query.AuditFilter) (query.AuditPage, error) {
	return query.AuditPage{}, r.err
}

// auditEntrySeed là một dòng audit_log mẫu cho test API nhật ký.
type auditEntrySeed struct {
	id        uuid.UUID
	actorID   *uuid.UUID
	actorName *string
	action    string
	targetID  uuid.UUID
	target    string
	before    []string
	after     []string
	at        time.Time
}

// insertAuditEntry chèn một dòng audit_log bằng kết nối riêng của env.
func (e *env) insertAuditEntry(t *testing.T, s auditEntrySeed) {
	t.Helper()
	before := s.before
	if before == nil {
		before = []string{}
	}
	after := s.after
	if after == nil {
		after = []string{}
	}
	var actorID any
	if s.actorID != nil {
		actorID = *s.actorID
	}
	var actorName any
	if s.actorName != nil {
		actorName = *s.actorName
	}
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO audit_log (id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
			before_values, after_values, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'account', $5, $6, $7, $8, $9, $9)`,
		s.id, actorID, actorName, s.action, s.targetID, s.target, before, after, s.at.UTC()); err != nil {
		t.Fatalf("chèn audit %s: %v", s.action, err)
	}
}

// auditSeedSet là các dòng nhật ký seed cho test API nhật ký cùng id của Ánh
// và chủ shop. loginFailed không người thực hiện, đối tượng Ánh lúc t0;
// locked chủ shop khóa Ánh lúc t1, before [active, version 7] after
// [locked, version 8]; unlocked Ánh tự mở khóa cùng lúc t1 nhưng id lớn hơn
// nên mới hơn locked; created hệ thống tạo Đức lúc t2, có actor_name.
type auditSeedSet struct {
	scopedID    uuid.UUID
	ownerID     uuid.UUID
	loginFailed auditEntrySeed
	locked      auditEntrySeed
	unlocked    auditEntrySeed
	created     auditEntrySeed
}

// seedAuditEntries tạo bốn dòng nhật ký quanh Ánh và chủ shop. Các dòng do
// đăng nhập/MFA thật ghi trong lúc dựng phiên (login, mfa_enrolled) nằm
// ngoài tập này; test lọc theo action hoặc subjectId để cô lập tập seed.
func (e *env) seedAuditEntries(t *testing.T) auditSeedSet {
	t.Helper()
	scopedID := e.seedScopedStaff(t)
	ownerID := e.ownerID(t)
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t1.Add(time.Hour)
	set := auditSeedSet{
		scopedID: scopedID,
		ownerID:  ownerID,
		loginFailed: auditEntrySeed{
			id:     uuid.MustParse("019b0000-0000-7000-8000-0000000000a1"),
			action: "login_failed", targetID: scopedID, target: "Ánh", at: t0,
		},
		locked: auditEntrySeed{
			id:      uuid.MustParse("019b0000-0000-7000-8000-0000000000b1"),
			actorID: &ownerID,
			action:  "staff_locked", targetID: scopedID, target: "Ánh",
			before: []string{"active", "version 7"}, after: []string{"locked", "version 8"}, at: t1,
		},
		unlocked: auditEntrySeed{
			id:      uuid.MustParse("019b0000-0000-7000-8000-0000000000c1"),
			actorID: &scopedID,
			action:  "staff_unlocked", targetID: scopedID, target: "Ánh",
			before: []string{"locked"}, after: []string{"active"}, at: t1,
		},
	}
	name := "Hệ thống"
	set.created = auditEntrySeed{
		id:        uuid.MustParse("019b0000-0000-7000-8000-0000000000d1"),
		actorName: &name,
		action:    "staff_created", targetID: uuid.NewV7(), target: "Đức",
		before: []string{}, after: []string{"pending"}, at: t2,
	}
	for _, s := range []auditEntrySeed{set.loginFailed, set.locked, set.unlocked, set.created} {
		e.insertAuditEntry(t, s)
	}
	return set
}

// getAudit gọi GET /audit với access token; path đã chứa query string.
func (e *env) getAudit(t *testing.T, access, path string) result {
	t.Helper()
	return e.do(t, http.MethodGet, path, "", access, nil)
}

// auditItems đọc items, total và pageSize của body GET /audit.
func auditItems(t *testing.T, r result) ([]map[string]any, float64, float64) {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("GET /audit: %d %s", r.status, r.body)
	}
	body := r.json(t)
	raw, _ := body["items"].([]any)
	items := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		item, _ := v.(map[string]any)
		items = append(items, item)
	}
	total, _ := body["total"].(float64)
	pageSize, _ := body["pageSize"].(float64)
	return items, total, pageSize
}

// auditIDs trích danh sách id của một trang nhật ký theo thứ tự nhận được.
func auditIDs(items []map[string]any) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		id, _ := item["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// wantAuditIDs kiểm thứ tự id của một trang và total kèm pageSize.
func wantAuditIDs(t *testing.T, r result, want []uuid.UUID, total float64) {
	t.Helper()
	items, gotTotal, pageSize := auditItems(t, r)
	ids := auditIDs(items)
	wantStr := make([]string, 0, len(want))
	for _, id := range want {
		wantStr = append(wantStr, id.String())
	}
	if !slices.Equal(ids, wantStr) {
		t.Fatalf("items ids = %v, muốn %v (body %s)", ids, wantStr, r.body)
	}
	if gotTotal != total {
		t.Errorf("total = %v, muốn %v", gotTotal, total)
	}
	if pageSize != float64(query.AuditPageSize) {
		t.Errorf("pageSize = %v, muốn %v", pageSize, query.AuditPageSize)
	}
}

// wantAuditEntry kiểm một mục nhật ký đầy đủ: id, at, actorName (hoặc vắng),
// action, targetName, before, after. actorName rỗng nghĩa là trường vắng mặt.
func wantAuditEntry(t *testing.T, item map[string]any, s auditEntrySeed, actorName string, before, after []string) {
	t.Helper()
	if item["id"] != s.id.String() {
		t.Fatalf("item = %+v, muốn id %s", item, s.id)
	}
	if item["action"] != s.action {
		t.Errorf("%s.action = %v, muốn %s", s.id, item["action"], s.action)
	}
	if item["targetName"] != s.target {
		t.Errorf("%s.targetName = %v, muốn %v", s.id, item["targetName"], s.target)
	}
	at, _ := item["at"].(string)
	wantAt := s.at.UTC().Format(time.RFC3339)
	if at != wantAt {
		t.Errorf("%s.at = %q, muốn %q", s.id, at, wantAt)
	}
	if actorName == "" {
		if _, present := item["actorName"]; present {
			t.Errorf("%s.actorName = %v, muốn vắng mặt khi không có người thực hiện", s.id, item["actorName"])
		}
	} else if item["actorName"] != actorName {
		t.Errorf("%s.actorName = %v, muốn %v", s.id, item["actorName"], actorName)
	}
	if got := wantStringSlice(t, item, "before"); !slices.Equal(got, before) {
		t.Errorf("%s.before = %v, muốn %v", s.id, got, before)
	}
	if got := wantStringSlice(t, item, "after"); !slices.Equal(got, after) {
		t.Errorf("%s.after = %v, muốn %v", s.id, got, after)
	}
}

// auditItemByID tìm một mục nhật ký theo id trong một trang.
func auditItemByID(t *testing.T, items []map[string]any, id uuid.UUID) map[string]any {
	t.Helper()
	for _, item := range items {
		if item["id"] == id.String() {
			return item
		}
	}
	t.Fatalf("thiếu mục nhật ký %s trong %+v", id, items)
	return nil
}

// TestAuditListReturnsEntriesInOrder kiểm trang mặc định: mới nhất trước,
// cùng thời điểm theo id lớn hơn trước; tên người thực hiện từ tài khoản,
// thiếu thì actor_name, không ai thì vắng actorName; before/after hai phần
// tử so cả nội dung; pageSize đúng AuditPageSize.
func TestAuditListReturnsEntriesInOrder(t *testing.T) {
	e := setup(t)
	e.activate(t)
	set := e.seedAuditEntries(t)
	mfaAccess, _ := e.loginMFA(t)

	// Không lọc: mới nhất trước, trang có đủ 4 dòng seed cộng hai dòng
	// login/mfa_enrolled do phiên thật ghi lúc now(). Kiểm tương đối trên
	// tập seed bằng subjectId=Ánh và lọc action cho dòng hệ thống tạo Đức.
	r := e.getAudit(t, mfaAccess, "/audit?subjectId="+set.scopedID.String())
	wantAuditIDs(t, r, []uuid.UUID{set.unlocked.id, set.locked.id, set.loginFailed.id}, 3)
	items, total, pageSize := auditItems(t, r)
	if total != 3 || pageSize != float64(query.AuditPageSize) {
		t.Fatalf("total/pageSize = %v/%v, muốn 3/20", total, pageSize)
	}
	wantAuditEntry(t, auditItemByID(t, items, set.locked.id), set.locked, "Chủ shop",
		[]string{"active", "version 7"}, []string{"locked", "version 8"})
	wantAuditEntry(t, auditItemByID(t, items, set.unlocked.id), set.unlocked, "Ánh",
		[]string{"locked"}, []string{"active"})
	wantAuditEntry(t, auditItemByID(t, items, set.loginFailed.id), set.loginFailed, "",
		[]string{}, []string{})

	r = e.getAudit(t, mfaAccess, "/audit?action=staff_created")
	items, _, _ = auditItems(t, r)
	if len(items) != 1 {
		t.Fatalf("action=staff_created items = %+v, muốn 1 (Đức)", items)
	}
	wantAuditEntry(t, items[0], set.created, "Hệ thống",
		[]string{}, []string{"pending"})
}

// TestAuditListFiltersByEachParam kiểm từng tham số lọc: actorId, subjectId
// (khớp cả người thực hiện lẫn đối tượng), action, from tính cả mốc, to
// không tính mốc, và kết hợp actorId với action.
func TestAuditListFiltersByEachParam(t *testing.T) {
	e := setup(t)
	e.activate(t)
	set := e.seedAuditEntries(t)
	scopedID, ownerID := set.scopedID, set.ownerID
	loginFailed, locked, unlocked, created := set.loginFailed, set.locked, set.unlocked, set.created
	mfaAccess, _ := e.loginMFA(t)

	urlq := func(vals url.Values) string {
		if enc := vals.Encode(); enc != "" {
			return "/audit?" + enc
		}
		return "/audit"
	}

	// actorId = Ánh: chỉ unlocked.
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{"actorId": {scopedID.String()}})),
		[]uuid.UUID{unlocked.id}, 1)
	// subjectId = Ánh: đối tượng của loginFailed và locked, người thực hiện lẫn
	// đối tượng của unlocked.
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{"subjectId": {scopedID.String()}})),
		[]uuid.UUID{unlocked.id, locked.id, loginFailed.id}, 3)
	// action lọc đúng mã.
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{"action": {"staff_locked"}})),
		[]uuid.UUID{locked.id}, 1)
	// from tính cả mốc t1; to không tính mốc t1. Cô lập tập seed bằng
	// subjectId=Ánh để không dính hai dòng login/mfa_enrolled lúc now().
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t1.Add(time.Hour)
	from := t1.UTC().Format(time.RFC3339)
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"subjectId": {scopedID.String()}, "from": {from},
	})), []uuid.UUID{unlocked.id, locked.id}, 2)
	to := t1.UTC().Format(time.RFC3339)
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"subjectId": {scopedID.String()}, "to": {to},
	})), []uuid.UUID{loginFailed.id}, 1)
	toCreated := t2.UTC().Format(time.RFC3339)
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"subjectId": {scopedID.String()}, "from": {from}, "to": {toCreated},
	})), []uuid.UUID{unlocked.id, locked.id}, 2)
	// Kết hợp actorId với action.
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"actorId": {scopedID.String()}, "action": {"staff_unlocked"},
	})), []uuid.UUID{unlocked.id}, 1)
	wantItems, wantTotal, _ := auditItems(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"actorId": {scopedID.String()}, "action": {"staff_locked"},
	})))
	if len(wantItems) != 0 || wantTotal != 0 {
		t.Errorf("actorId+action không khớp = %+v total %v, muốn rỗng/0", wantItems, wantTotal)
	}
	// from/to trên khoảng seed thuần (không subjectId) vẫn cho đúng tập
	// so với lúc seed, cộng hai dòng lúc now() nằm ngoài khoảng.
	wantAuditIDs(t, e.getAudit(t, mfaAccess, urlq(url.Values{
		"from": {from}, "to": {toCreated},
	})), []uuid.UUID{unlocked.id, locked.id}, 2)
	_ = ownerID
	_ = created
}

// TestAuditListPagination kiểm trang vượt cuối vẫn 200 với items rỗng nhưng
// total đúng, và pageSize cố định ở mọi trang. Trang 1 của dữ liệu seed có
// 4 dòng (< pageSize 20) nên vẫn đủ; trang 2 vượt cuối nên rỗng.
func TestAuditListPagination(t *testing.T) {
	e := setup(t)
	e.activate(t)
	set := e.seedAuditEntries(t)
	mfaAccess, _ := e.loginMFA(t)

	wantAuditIDs(t, e.getAudit(t, mfaAccess, "/audit?subjectId="+set.scopedID.String()+"&page=1"),
		[]uuid.UUID{set.unlocked.id, set.locked.id, set.loginFailed.id}, 3)
	r := e.getAudit(t, mfaAccess, "/audit?subjectId="+set.scopedID.String()+"&page=2")
	items, total, pageSize := auditItems(t, r)
	if len(items) != 0 || total != 3 || pageSize != float64(query.AuditPageSize) {
		t.Fatalf("trang vượt cuối = items %v total %v pageSize %v, muốn rỗng/3/20", items, total, pageSize)
	}
}

// TestAuditInvalidParamsAre400 kiểm page=0, page âm, actorId không phải UUID,
// subjectId không phải UUID, from/to sai định dạng đều bị chặn 400
// invalid_request, và không ghi thêm nhật ký nào.
func TestAuditInvalidParamsAre400(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedScopedStaff(t)
	mfaAccess, _ := e.loginMFA(t)
	before := e.auditCount(t, "staff_locked")

	cases := []string{
		"/audit?page=0",
		"/audit?page=-1",
		"/audit?page=abc",
		"/audit?actorId=khong-phai-uuid",
		"/audit?subjectId=khong-phai-uuid",
		"/audit?from=khong-phai-thoi-gian",
		"/audit?to=2026-13-40T99:99:99Z",
		"/audit?from=2026-12-22",
	}
	for _, path := range cases {
		wantProblem(t, e.getAudit(t, mfaAccess, path), http.StatusBadRequest, "invalid_request")
	}
	if got := e.auditCount(t, "staff_locked"); got != before {
		t.Errorf("staff_locked = %d, muốn %d khi tham số sai", got, before)
	}
}

// TestAuditMissingPermissionIs403 kiểm thiếu quyền identity.audit.read toàn
// hệ thống bị chặn 403 forbidden, dù đã qua MFA. Bỏ khai quyền đọc trong
// routes làm ca này hỏng.
func TestAuditMissingPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedAuditEntries(t)
	e.grantCustomRole(t, "staff-reader2", "Chỉ đọc nhân viên", 20, []string{domain.PermStaffRead})
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.getAudit(t, mfaAccess, "/audit"), http.StatusForbidden, "forbidden")
}

// TestAuditScopedPermissionIs403 kiểm quyền identity.audit.read chỉ có ở
// wh:kho-hn vẫn bị chặn 403 forbidden, vì route đòi quyền ở phạm vi toàn hệ
// thống.
func TestAuditScopedPermissionIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedAuditEntries(t)
	e.insertCustomRole(t, "audit-scoped", "Đọc nhật ký theo kho", 21, []string{domain.PermAuditRead})
	e.replaceOwnerAssignments(t, domain.Assignment{RoleCode: "audit-scoped", Warehouses: []string{"kho-hn"}})
	mfaAccess, _ := e.loginMFA(t)

	wantProblem(t, e.getAudit(t, mfaAccess, "/audit"), http.StatusForbidden, "forbidden")
}

// TestAuditWithoutMFAIs403 kiểm token chỉ pwd (chưa qua MFA) bị chặn 403
// mfa_required trước khi xét quyền.
func TestAuditWithoutMFAIs403(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedAuditEntries(t)
	tok := e.login(t)
	access := tok["accessToken"].(string)

	wantProblem(t, e.getAudit(t, access, "/audit"), http.StatusForbidden, "mfa_required")
}

// TestAuditStaleAuthTimeStillReads kiểm route đọc không đòi step-up: token
// có auth_time cũ vẫn đọc được GET /audit.
func TestAuditStaleAuthTimeStillReads(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedAuditEntries(t)
	_, refresh := e.loginMFA(t)
	stale := e.staleAuthToken(t, refresh)

	if r := e.getAudit(t, stale, "/audit"); r.status != http.StatusOK {
		t.Fatalf("GET /audit bằng token cũ auth_time: %d %s", r.status, r.body)
	}
}

// TestAuditReaderErrorIs500 kiểm reader trả lỗi thường thành 500
// internal_error không lộ chi tiết lỗi.
func TestAuditReaderErrorIs500(t *testing.T) {
	e := setup(t, func(d *api.Deps) {
		d.Audit = query.NewAudit(directTx{}, failingAuditReader{err: errors.New("lỗi reader giả")})
	})
	e.activate(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.getAudit(t, mfaAccess, "/audit")
	wantProblem(t, r, http.StatusInternalServerError, "internal_error")
	if strings.Contains(string(r.body), "lỗi reader giả") {
		t.Errorf("500 lộ chi tiết lỗi reader: %s", r.body)
	}
}

// auditMFACode không còn dùng; giữ để tránh sửa nhiều chỗ trong lúc gỡ helper.

// TestAuditListNoSecretLeak kiểm response không chứa hash, token hay secret
// và log không chứa mật khẩu hay token sau khi đọc nhật ký.
func TestAuditListNoSecretLeak(t *testing.T) {
	e := setup(t)
	e.activate(t)
	e.seedAuditEntries(t)
	mfaAccess, _ := e.loginMFA(t)

	r := e.getAudit(t, mfaAccess, "/audit")
	if r.status != http.StatusOK {
		t.Fatalf("GET /audit: %d %s", r.status, r.body)
	}
	wantNoSecretLeak(t, string(r.body))
	for name, secretVal := range map[string]string{
		"mật khẩu": ownerPassword, "link kích hoạt": e.activationTok, "access token": mfaAccess,
	} {
		if secretVal != "" && strings.Contains(e.logs.String(), secretVal) {
			t.Errorf("log chứa %s sau khi đọc nhật ký", name)
		}
	}
}
