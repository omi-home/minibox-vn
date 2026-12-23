package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/pkg/uow"
	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/store"

	"uuid"
)

// auditEntry là một dòng audit_log mẫu cho test đọc nhật ký.
type auditEntry struct {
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

// auditSetup dựng DB đã migrate và trả pool cùng UnitOfWork.
func auditSetup(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork) {
	t.Helper()
	return setup(t)
}

// insertAuditAccount tạo tài khoản staff với email và tên hiển thị cho trước.
func insertAuditAccount(t *testing.T, pool *pgxpool.Pool, email, displayName string) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	_, err := pool.Exec(context.Background(), `
		INSERT INTO account (id, kind, email, email_normalized, display_name, status, version, created_at, updated_at)
		VALUES ($1, 'staff', $2, $2, $3, 'active', 1, $4, $4)`, id, email, displayName, now)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// insertAudit chèn một dòng audit_log; before/after nil thành mảng rỗng như Writer.
func insertAudit(t *testing.T, pool *pgxpool.Pool, e auditEntry) {
	t.Helper()
	if e.before == nil {
		e.before = []string{}
	}
	if e.after == nil {
		e.after = []string{}
	}
	var actorID any
	if e.actorID != nil {
		actorID = *e.actorID
	}
	var actorName any
	if e.actorName != nil {
		actorName = *e.actorName
	}
	_, err := pool.Exec(context.Background(), `
		INSERT INTO audit_log (id, actor_account_id, actor_name, action, target_kind, target_id, target_name,
			before_values, after_values, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'account', $5, $6, $7, $8, $9, $9)`,
		e.id, actorID, actorName, e.action, e.targetID, e.target, e.before, e.after, e.at.UTC())
	if err != nil {
		t.Fatal(err)
	}
}

func strPtr(s string) *string        { return &s }
func uuidPtr(u uuid.UUID) *uuid.UUID { return &u }

// listAudit gọi Audit.List trong một transaction.
func listAudit(t *testing.T, u *uow.UnitOfWork, f query.AuditFilter) query.AuditPage {
	t.Helper()
	useCase := query.NewAudit(u, store.NewAuditReader())
	var page query.AuditPage
	err := u.Do(context.Background(), func(ctx context.Context) error {
		p, err := useCase.List(ctx, f)
		page = p
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// idsOf trích danh sách id của một trang.
func idsOf(p query.AuditPage) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(p.Items))
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

// wantIDs kiểm tra thứ tự id đúng như kỳ vọng.
func wantIDs(t *testing.T, p query.AuditPage, want []uuid.UUID) {
	t.Helper()
	got := idsOf(p)
	if len(got) != len(want) {
		t.Fatalf("ids = %v, muốn %v (trang %+v)", got, want, p)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids[%d] = %v, muốn %v (đầy đủ %v)", i, got[i], want[i], got)
		}
	}
}

// seedAudit tạo 2 tài khoản và 3 dòng nhật ký, trả về các id theo thứ tự mong đợi:
// mới nhất trước là [c b a] với b, c cùng thời điểm và c có id lớn hơn.
func seedAudit(t *testing.T) (*pgxpool.Pool, *uow.UnitOfWork, uuid.UUID, uuid.UUID, auditEntry, auditEntry, auditEntry) {
	t.Helper()
	pool, u := auditSetup(t)
	actor := insertAuditAccount(t, pool, "actor@minibox.vn", "Người thực hiện")
	target := insertAuditAccount(t, pool, "target@minibox.vn", "Đối tượng")
	other := insertAuditAccount(t, pool, "other@minibox.vn", "Người khác")

	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	// b và c cùng thời điểm t1; c có id lớn hơn nên đứng trước b.
	b := auditEntry{
		id: uuid.MustParse("019b0000-0000-7000-8000-0000000000b0"), actorID: &actor,
		action: "staff_locked", targetID: other, target: "Người khác",
		before: []string{"active"}, after: []string{"locked"}, at: t1,
	}
	c := auditEntry{
		id: uuid.MustParse("019b0000-0000-7000-8000-0000000000c0"), actorID: &actor, actorName: strPtr("Tên cũ"),
		action: "staff_unlocked", targetID: target, target: "Đối tượng",
		before: []string{"locked"}, after: []string{"active"}, at: t1,
	}
	a := auditEntry{
		id: uuid.MustParse("019b0000-0000-7000-8000-0000000000a0"), actorID: &target,
		action: "login", targetID: target, target: "Đối tượng",
		before: []string{}, after: []string{}, at: t0,
	}
	insertAudit(t, pool, a)
	insertAudit(t, pool, b)
	insertAudit(t, pool, c)
	return pool, u, actor, target, a, b, c
}

func TestAuditReadOrder(t *testing.T) {
	_, u, _, _, a, b, c := seedAudit(t)
	page := listAudit(t, u, query.AuditFilter{Page: 1})
	if page.Total != 3 {
		t.Fatalf("Total = %d, muốn 3", page.Total)
	}
	wantIDs(t, page, []uuid.UUID{c.id, b.id, a.id})
	// Tên người thực hiện lấy từ account, thiếu thì lấy actor_name.
	if got := page.Items[0].ActorName; got != "Người thực hiện" {
		t.Errorf("ActorName của dòng có account = %q, muốn tên từ account", got)
	}
	if page.Items[0].Action != "staff_unlocked" || page.Items[0].TargetName != "Đối tượng" {
		t.Errorf("dòng đầu = %+v", page.Items[0])
	}
	if len(page.Items[0].Before) != 1 || page.Items[0].Before[0] != "locked" {
		t.Errorf("Before = %v, muốn [locked]", page.Items[0].Before)
	}
	if len(page.Items[0].After) != 1 || page.Items[0].After[0] != "active" {
		t.Errorf("After = %v, muốn [active]", page.Items[0].After)
	}
	if !page.Items[0].At.Equal(c.at.UTC()) {
		t.Errorf("At = %v, muốn %v", page.Items[0].At, c.at.UTC())
	}
	if got := page.Items[2].ActorName; got != "Đối tượng" {
		t.Errorf("ActorName dòng login = %q, muốn tên từ account", got)
	}
}

func TestAuditReadActorNameFallback(t *testing.T) {
	pool, u := auditSetup(t)
	target := insertAuditAccount(t, pool, "fallback-target@minibox.vn", "Đối tượng")
	// Không có người thực hiện nhưng có actor_name: hệ thống ghi.
	sys := auditEntry{
		id: uuid.MustParse("019b0000-0000-7000-8000-0000000000d0"), actorName: strPtr("Hệ thống"),
		action: "staff_created", targetID: target, target: "Đối tượng", at: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
	}
	// Không có người thực hiện và không có actor_name: tên rỗng.
	anon := auditEntry{
		id:     uuid.MustParse("019b0000-0000-7000-8000-0000000000e0"),
		action: "login_failed", targetID: target, target: "Đối tượng", at: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
	}
	insertAudit(t, pool, sys)
	insertAudit(t, pool, anon)

	page := listAudit(t, u, query.AuditFilter{Page: 1})
	if page.Total != 2 {
		t.Fatalf("Total = %d, muốn 2", page.Total)
	}
	wantIDs(t, page, []uuid.UUID{anon.id, sys.id})
	if page.Items[0].ActorName != "" {
		t.Errorf("dòng không người thực hiện: ActorName = %q, muốn rỗng", page.Items[0].ActorName)
	}
	if page.Items[1].ActorName != "Hệ thống" {
		t.Errorf("dòng hệ thống: ActorName = %q, muốn Hệ thống", page.Items[1].ActorName)
	}
}

func TestAuditReadFilters(t *testing.T) {
	_, u, actor, target, a, b, c := seedAudit(t)
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)

	// ActorID lọc theo người thực hiện.
	page := listAudit(t, u, query.AuditFilter{ActorID: &actor, Page: 1})
	wantIDs(t, page, []uuid.UUID{c.id, b.id})
	if page.Total != 2 {
		t.Errorf("lọc ActorID: Total = %d, muốn 2", page.Total)
	}

	// SubjectID khớp cả người thực hiện lẫn đối tượng: target vừa là người thực hiện
	// dòng login, vừa là đối tượng của dòng staff_unlocked.
	page = listAudit(t, u, query.AuditFilter{SubjectID: &target, Page: 1})
	wantIDs(t, page, []uuid.UUID{c.id, a.id})
	if page.Total != 2 {
		t.Errorf("lọc SubjectID: Total = %d, muốn 2", page.Total)
	}

	// Action lọc đúng mã.
	page = listAudit(t, u, query.AuditFilter{Action: "staff_locked", Page: 1})
	wantIDs(t, page, []uuid.UUID{b.id})

	// From tính cả mốc, To không tính mốc.
	page = listAudit(t, u, query.AuditFilter{From: &t1, Page: 1})
	wantIDs(t, page, []uuid.UUID{c.id, b.id})
	page = listAudit(t, u, query.AuditFilter{To: &t1, Page: 1})
	wantIDs(t, page, []uuid.UUID{a.id})
	page = listAudit(t, u, query.AuditFilter{From: &t0, To: &t1, Page: 1})
	wantIDs(t, page, []uuid.UUID{a.id})
	// From sau To: rỗng nhưng vẫn đúng Total 0.
	page = listAudit(t, u, query.AuditFilter{From: &t1, To: &t0, Page: 1})
	if page.Total != 0 || len(page.Items) != 0 {
		t.Errorf("From sau To: %+v, muốn rỗng Total 0", page)
	}
	// Kết hợp nhiều bộ lọc.
	page = listAudit(t, u, query.AuditFilter{ActorID: &actor, Action: "staff_unlocked", Page: 1})
	wantIDs(t, page, []uuid.UUID{c.id})
}

func TestAuditReadPagination(t *testing.T) {
	pool, u := auditSetup(t)
	target := insertAuditAccount(t, pool, "page-target@minibox.vn", "Đối tượng")
	base := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	// 25 dòng với thời điểm tăng dần: trang 1 có 20 dòng mới nhất, trang 2 có 5 dòng
	// cũ nhất, trang vượt cuối rỗng nhưng Total vẫn đúng.
	ids := make([]uuid.UUID, 25)
	for i := 0; i < 25; i++ {
		ids[i] = uuid.NewV7()
		insertAudit(t, pool, auditEntry{
			id: ids[i], action: "login", targetID: target, target: "Đối tượng",
			at: base.Add(time.Duration(i) * time.Minute),
		})
	}
	if query.AuditPageSize != 20 {
		t.Fatalf("AuditPageSize = %d, muốn 20", query.AuditPageSize)
	}
	page1 := listAudit(t, u, query.AuditFilter{Page: 1})
	if page1.Total != 25 {
		t.Fatalf("trang 1: Total = %d, muốn 25", page1.Total)
	}
	if len(page1.Items) != 20 {
		t.Fatalf("trang 1: có %d dòng, muốn 20", len(page1.Items))
	}
	if page1.Items[0].ID != ids[24] || page1.Items[19].ID != ids[5] {
		t.Fatalf("trang 1: đầu %v cuối %v, muốn %v..%v", page1.Items[0].ID, page1.Items[19].ID, ids[24], ids[5])
	}
	page2 := listAudit(t, u, query.AuditFilter{Page: 2})
	if page2.Total != 25 || len(page2.Items) != 5 {
		t.Fatalf("trang 2: %+v, muốn Total 25 và 5 dòng", page2)
	}
	if page2.Items[0].ID != ids[4] || page2.Items[4].ID != ids[0] {
		t.Fatalf("trang 2: đầu %v cuối %v, muốn %v..%v", page2.Items[0].ID, page2.Items[4].ID, ids[4], ids[0])
	}
	// Trang vượt cuối: rỗng nhưng Total đúng.
	page3 := listAudit(t, u, query.AuditFilter{Page: 3})
	if page3.Total != 25 || len(page3.Items) != 0 {
		t.Fatalf("trang vượt cuối: %+v, muốn rỗng và Total 25", page3)
	}
	// Page rất lớn không được tràn số ở OFFSET: vẫn rỗng và Total đúng.
	for _, p := range []int{107374184, 214748366} {
		huge := listAudit(t, u, query.AuditFilter{Page: p})
		if huge.Total != 25 || len(huge.Items) != 0 {
			t.Fatalf("Page %d: %+v, muốn rỗng và Total 25", p, huge)
		}
	}
	// Page nhỏ hơn 1 cũng như trang 1.
	page0 := listAudit(t, u, query.AuditFilter{Page: 0})
	if page0.Total != 25 || len(page0.Items) != 20 || page0.Items[0].ID != ids[24] {
		t.Fatalf("Page 0 phải như trang 1: %+v", page0)
	}
}
