package command_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// assignEnv bọc staffEnv, thêm use case ChangeAssignments và SessionRepo thật.
type assignEnv struct {
	*staffEnv
	change   *command.ChangeAssignments
	sessions *store.SessionRepo
	// roles là RoleRepo thật, dùng khi test cần sửa quyền của một vai trò.
	roles *store.RoleRepo
}

func newAssignEnv(t *testing.T) *assignEnv {
	t.Helper()
	s := newStaffEnv(t)
	e := &assignEnv{
		staffEnv: s,
		sessions: store.NewSessionRepo(s.pool),
		roles:    store.NewRoleRepo(),
	}
	e.change = command.NewChangeAssignments(e.tx, e.accounts, e.roles, e.assignments, s.auditor, e.clock)
	return e
}

// soloEnv là env sạch tự dựng trực tiếp từ setup(t) (không qua newStaffEnv):
// dùng khi test cần đếm chủ shop chính xác, vì staffEnv đã chứa sẵn hai chủ shop active.
type soloEnv struct {
	*assignEnv
	actorIDs []uuid.UUID
}

func newSoloEnv(t *testing.T, actors ...string) *soloEnv {
	t.Helper()
	base := setup(t)
	s := &staffEnv{env: base, auditor: audit.Writer{}}
	ae := &assignEnv{
		staffEnv: s,
		sessions: store.NewSessionRepo(base.pool),
		roles:    store.NewRoleRepo(),
	}
	ae.change = command.NewChangeAssignments(ae.tx, ae.accounts, ae.roles, ae.assignments, s.auditor, ae.clock)
	e := &soloEnv{assignEnv: ae}
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	for _, email := range actors {
		id := uuid.NewV7()
		acc := domain.RestoreAccount(id, domain.KindStaff, email, email, nil, "Diễn Viên "+email, "hash", domain.StatusActive, 1, now, now)
		if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
			if err := e.accounts.Add(ctx, acc); err != nil {
				return err
			}
			return e.assignments.Replace(ctx, id, []domain.Assignment{{RoleCode: domain.OwnerRole}}, now)
		}); err != nil {
			t.Fatalf("tạo actor %s: %v", email, err)
		}
		e.actorIDs = append(e.actorIDs, id)
	}
	return e
}

func (e *soloEnv) actorID() uuid.UUID { return e.actorIDs[0] }

// ownerActorCtx trả context mang người thực hiện là chủ shop thật trong DB.
func (e *soloEnv) ownerActorCtx() context.Context {
	return e.actorCtx(e.actorID(), domain.Permissions()...)
}

// activeOwners đếm chủ shop đang hoạt động ngoài transaction của use case.
func (e *assignEnv) activeOwners(t *testing.T) int {
	t.Helper()
	var n int
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		n, err = e.assignments.ActiveOwners(ctx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// soloActorIDs trả các actor id đã tạo trong soloEnv theo thứ tự truyền vào.
func soloActorIDs(t *testing.T, e *soloEnv) []uuid.UUID {
	t.Helper()
	if len(e.actorIDs) == 0 {
		t.Fatal("soloEnv chưa có actor nào")
	}
	return e.actorIDs
}

// account đọc lại tài khoản bằng kết nối riêng trong transaction ngắn, ngoài transaction của use case.
func (e *assignEnv) account(t *testing.T, id uuid.UUID) *domain.Account {
	t.Helper()
	var acc *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		acc, err = e.accounts.ByID(ctx, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return acc
}

// grants đọc lại phân công của tài khoản.
func (e *assignEnv) grants(t *testing.T, id uuid.UUID) []domain.Grant {
	t.Helper()
	var grants []domain.Grant
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		grants, err = e.assignments.Grants(ctx, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return grants
}

func (e *assignEnv) addStaff(t *testing.T, email, display string, status domain.AccountStatus, assignments []domain.Assignment) uuid.UUID {
	t.Helper()
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	id := uuid.NewV7()
	hash := ""
	if status == domain.StatusActive {
		hash = "hash"
	}
	acc := domain.RestoreAccount(id, domain.KindStaff, email, email, nil, display, hash, status, 1, now, now)
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		if err := e.accounts.Add(ctx, acc); err != nil {
			return err
		}
		if len(assignments) > 0 {
			return e.assignments.Replace(ctx, id, assignments, now)
		}
		return nil
	}); err != nil {
		t.Fatalf("tạo nhân viên %s: %v", email, err)
	}
	return id
}

// addCustomer thêm tài khoản khách active và trả id.
func (e *assignEnv) addCustomer(t *testing.T, email, display string) uuid.UUID {
	t.Helper()
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	id := uuid.NewV7()
	acc := domain.RestoreAccount(id, domain.KindCustomer, email, email, nil, display, "hash", domain.StatusActive, 1, now, now)
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		return e.accounts.Add(ctx, acc)
	}); err != nil {
		t.Fatalf("tạo khách %s: %v", email, err)
	}
	return id
}

// addSession thêm một phiên thật cho accountID và trả chính phiên đó.
func (e *assignEnv) addSession(t *testing.T, accountID uuid.UUID) domain.Session {
	t.Helper()
	now := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	s := domain.NewSession(uuid.NewV7(), accountID, now)
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		return e.sessions.Add(ctx, s, domain.HashSecret(s.ID().String()))
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

// sessionRevoked đọc revoked_at của phiên bằng kết nối riêng.
func (e *assignEnv) sessionRevoked(t *testing.T, sessionID uuid.UUID) bool {
	t.Helper()
	var revoked bool
	if err := e.pool.QueryRow(context.Background(),
		"SELECT revoked_at IS NOT NULL FROM refresh_session WHERE id = $1", sessionID).Scan(&revoked); err != nil {
		t.Fatal(err)
	}
	return revoked
}

func TestChangeAssignmentsChangesWithAuditLabelsAndVersion(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "doanh@minibox.vn", "Người Bị Đổi", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}}})
	version := e.account(t, target).Version()
	sess := e.addSession(t, target)

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version,
		Assignments: []domain.Assignment{{RoleCode: "sales"}},
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	got := e.account(t, target)
	if got.Version() != version+1 {
		t.Fatalf("version = %d, muốn %d (version cũ %d)", got.Version(), version+1, version)
	}
	if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "sales" {
		t.Fatalf("grants = %+v, muốn đúng sales", grants)
	}
	if e.sessionRevoked(t, sess.ID()) {
		t.Fatal("phiên của người bị đổi bị thu hồi, muốn giữ nguyên")
	}

	rows := e.auditRows(t)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1 assignment_changed: %+v", len(rows), rows)
	}
	r := rows[0]
	wantBefore := []string{"Nhân viên kho: kho-hn"}
	wantAfter := []string{"Bán hàng và CSKH: Toàn hệ thống"}
	if r.Action != app.ActionAssignmentChanged || r.TargetKind != "account" || r.TargetID != target ||
		r.TargetName != "Người Bị Đổi" || !slices.Equal(r.Before, wantBefore) || !slices.Equal(r.After, wantAfter) {
		t.Fatalf("audit row = %+v, muốn assignment_changed target %s before %v after %v", r, target, wantBefore, wantAfter)
	}
	if r.ActorID == nil || *r.ActorID != e.ownerID {
		t.Fatalf("ActorID = %v, muốn %s", r.ActorID, e.ownerID)
	}
}

func TestChangeAssignmentsStaleVersionConflict(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "cu@minibox.vn", "Người Cũ", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	version := e.account(t, target).Version()

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version - 1,
		Assignments: []domain.Assignment{{RoleCode: "sales"}},
	})
	wantCode(t, err, "conflict")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("version cũ phải là Conflict, nhận %v", err)
	}
	if got := e.account(t, target); got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d (không đổi gì khi xung đột)", got.Version(), version)
	}
	if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "warehouse" {
		t.Fatalf("grants = %+v, muốn giữ warehouse", grants)
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi khi xung đột", len(rows))
	}
}

func TestChangeAssignmentsRemovingLastOwner(t *testing.T) {
	// Env sạch với đúng một chủ shop active: gỡ owner của người đó phải bị chặn.
	// (Không dùng newAssignEnv vì staffEnv đã chứa sẵn hai chủ shop active.)
	e := newSoloEnv(t, "chu-duy-nhat@minibox.vn")
	version := e.account(t, e.actorID()).Version()
	if n := e.activeOwners(t); n != 1 {
		t.Fatalf("ActiveOwners khởi đầu = %d, muốn 1", n)
	}

	err := e.change.Handle(e.ownerActorCtx(), command.ChangeAssignmentsInput{
		AccountID:   e.actorID(),
		Version:     version,
		Assignments: []domain.Assignment{{RoleCode: "warehouse"}},
	})
	wantCode(t, err, "last_owner")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("last_owner phải là Conflict, nhận %v", err)
	}
	if grants := e.grants(t, e.actorID()); !domain.IsOwner(grants) {
		t.Fatalf("grants = %+v, muốn vẫn là owner", grants)
	}
	if got := e.account(t, e.actorID()); got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d", got.Version(), version)
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeAssignmentsSecondOwnerCanBeRemoved(t *testing.T) {
	e := newAssignEnv(t)
	second := e.addStaff(t, "chu-hai@minibox.vn", "Chủ Hai", domain.StatusActive,
		[]domain.Assignment{{RoleCode: domain.OwnerRole}})
	version := e.account(t, second).Version()

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   second,
		Version:     version,
		Assignments: []domain.Assignment{{RoleCode: "sales"}},
	})
	if err != nil {
		t.Fatalf("Handle gỡ owner khi còn chủ shop khác phải đạt: %v", err)
	}
	if grants := e.grants(t, second); len(grants) != 1 || grants[0].RoleCode != "sales" {
		t.Fatalf("grants = %+v, muốn đúng sales", grants)
	}
	rows := e.auditRows(t)
	if len(rows) != 1 || rows[0].Action != app.ActionAssignmentChanged {
		t.Fatalf("audit rows = %+v, muốn 1 assignment_changed", rows)
	}
	if !slices.Equal(rows[0].Before, []string{"Chủ shop: Toàn hệ thống"}) ||
		!slices.Equal(rows[0].After, []string{"Bán hàng và CSKH: Toàn hệ thống"}) {
		t.Fatalf("audit before/after = %v/%v", rows[0].Before, rows[0].After)
	}
}

func TestChangeAssignmentsPrivilegeExceeded(t *testing.T) {
	t.Run("thêm vai trò có quyền mình không có", func(t *testing.T) {
		e := newAssignEnv(t)
		target := e.addStaff(t, "them@minibox.vn", "Người Thêm", domain.StatusActive,
			[]domain.Assignment{{RoleCode: "warehouse"}})
		version := e.account(t, target).Version()
		// Người quản lý chỉ có quyền tạo nhân viên, không có quyền nào của vai trò technical.
		ctx := currentuser.With(context.Background(), currentuser.User{
			ID:                    e.managerID,
			Kind:                  "staff",
			AuthenticatedAt:       staffNow,
			AuthenticationMethods: []string{"pwd", "mfa"},
			Permissions:           map[string][]string{"*": {domain.PermStaffManage}},
		})
		err := e.change.Handle(ctx, command.ChangeAssignmentsInput{
			AccountID:   target,
			Version:     version,
			Assignments: []domain.Assignment{{RoleCode: "technical"}},
		})
		wantCode(t, err, "privilege_exceeded")
		if _, kind, ok := apperrOf(err); !ok || kind != apperr.Forbidden {
			t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
		}
		if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "warehouse" {
			t.Fatalf("grants = %+v, muốn giữ warehouse", grants)
		}
		if got := e.account(t, target); got.Version() != version {
			t.Fatalf("version = %d, muốn giữ %d", got.Version(), version)
		}
		if rows := e.auditRows(t); len(rows) != 0 {
			t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
		}
	})

	t.Run("gỡ vai trò có quyền mình không có", func(t *testing.T) {
		e := newAssignEnv(t)
		target := e.addStaff(t, "go@minibox.vn", "Người Gỡ", domain.StatusActive,
			[]domain.Assignment{{RoleCode: "technical"}})
		version := e.account(t, target).Version()
		ctx := currentuser.With(context.Background(), currentuser.User{
			ID:                    e.managerID,
			Kind:                  "staff",
			AuthenticatedAt:       staffNow,
			AuthenticationMethods: []string{"pwd", "mfa"},
			Permissions:           map[string][]string{"*": {domain.PermStaffManage}},
		})
		err := e.change.Handle(ctx, command.ChangeAssignmentsInput{
			AccountID:   target,
			Version:     version,
			Assignments: nil,
		})
		wantCode(t, err, "privilege_exceeded")
		if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "technical" {
			t.Fatalf("grants = %+v, muốn giữ technical", grants)
		}
		if rows := e.auditRows(t); len(rows) != 0 {
			t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
		}
	})
}

func TestChangeAssignmentsKeepsSessionsAndHandlesEmpty(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "rong@minibox.vn", "Người Rỗng", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}}})
	version := e.account(t, target).Version()
	sess := e.addSession(t, target)

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version,
		Assignments: nil,
	})
	if err != nil {
		t.Fatalf("Handle đổi sang rỗng: %v", err)
	}
	if grants := e.grants(t, target); len(grants) != 0 {
		t.Fatalf("grants = %+v, muốn rỗng", grants)
	}
	if e.sessionRevoked(t, sess.ID()) {
		t.Fatal("phiên của người bị đổi bị thu hồi, muốn giữ nguyên")
	}
	rows := e.auditRows(t)
	if len(rows) != 1 || rows[0].Action != app.ActionAssignmentChanged {
		t.Fatalf("audit rows = %+v, muốn 1 assignment_changed", rows)
	}
	if !slices.Equal(rows[0].Before, []string{"Nhân viên kho: kho-hn"}) || len(rows[0].After) != 0 {
		t.Fatalf("audit before/after = %v/%v", rows[0].Before, rows[0].After)
	}
}

func TestChangeAssignmentsUnknownRoleAssignmentInvalid(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "la@minibox.vn", "Người Lạ", domain.StatusActive, nil)
	version := e.account(t, target).Version()

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version,
		Assignments: []domain.Assignment{{RoleCode: "khong-ton-tai"}},
	})
	wantCode(t, err, "assignment_invalid")
	if grants := e.grants(t, target); len(grants) != 0 {
		t.Fatalf("grants = %+v, muốn rỗng (không đổi gì)", grants)
	}
}

func TestChangeAssignmentsNotFoundAndUnauthorized(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "ton-tai@minibox.vn", "Người Tồn Tại", domain.StatusActive, nil)
	version := e.account(t, target).Version()

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   uuid.NewV7(),
		Version:     1,
		Assignments: nil,
	})
	wantCode(t, err, "not_found")

	err = e.change.Handle(context.Background(), command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version,
		Assignments: nil,
	})
	wantCode(t, err, "unauthorized")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Unauthorized {
		t.Fatalf("unauthorized phải là Unauthorized, nhận %v", err)
	}
}

func TestChangeAssignmentsCustomerIsNotFound(t *testing.T) {
	e := newAssignEnv(t)
	customer := e.addCustomer(t, "khach@minibox.vn", "Khách Hàng")
	version := e.account(t, customer).Version()

	err := e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
		AccountID:   customer,
		Version:     version,
		Assignments: []domain.Assignment{{RoleCode: "sales"}},
	})
	wantCode(t, err, "not_found")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.NotFound {
		t.Fatalf("khách phải trả NotFound như tài khoản không tồn tại, nhận %v", err)
	}
	if got := e.account(t, customer); got.Version() != version {
		t.Fatalf("version khách = %d, muốn giữ %d (không đổi gì)", got.Version(), version)
	}
	if grants := e.grants(t, customer); len(grants) != 0 {
		t.Fatalf("grants khách = %+v, muốn rỗng (không đổi gì)", grants)
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeAssignmentsStaleVersionBeatsPrivilege(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "cu-quyen@minibox.vn", "Người Cũ Quyền", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	version := e.account(t, target).Version()
	// Manager thiếu quyền của technical, nhưng version đã cũ: Conflict phải thắng.
	ctx := e.actorCtx(e.managerID, domain.PermStaffManage)

	err := e.change.Handle(ctx, command.ChangeAssignmentsInput{
		AccountID:   target,
		Version:     version - 1,
		Assignments: []domain.Assignment{{RoleCode: "technical"}},
	})
	wantCode(t, err, "conflict")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("version cũ phải thắng privilege, nhận %v", err)
	}
	if got := e.account(t, target); got.Version() != version {
		t.Fatalf("version = %d, muốn giữ %d", got.Version(), version)
	}
	if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "warehouse" {
		t.Fatalf("grants = %+v, muốn giữ warehouse", grants)
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestChangeAssignmentsConcurrentSameVersionOneSucceeds(t *testing.T) {
	e := newAssignEnv(t)
	target := e.addStaff(t, "song-song@minibox.vn", "Người Song", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	version := e.account(t, target).Version()

	errs := make([]error, 2)
	done := make(chan struct{}, 2)
	for i := range errs {
		go func(i int) {
			errs[i] = e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
				AccountID:   target,
				Version:     version,
				Assignments: []domain.Assignment{{RoleCode: "sales"}},
			})
			done <- struct{}{}
		}(i)
	}
	<-done
	<-done

	ok, conflict := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		default:
			var ae *apperr.Error
			if errors.As(err, &ae) && ae.Code == "conflict" && ae.Kind == apperr.Conflict {
				conflict++
			} else {
				t.Fatalf("lỗi không mong đợi: %v", err)
			}
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("thành công %d, conflict %d; muốn 1 và 1 (errs = %v)", ok, conflict, errs)
	}
	if got := e.account(t, target); got.Version() != version+1 {
		t.Fatalf("version = %d, muốn %d", got.Version(), version+1)
	}
	if rows := e.auditRows(t); len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1", len(rows))
	}
}

func TestChangeAssignmentsConcurrentRemoveLastOwnerKeepsOne(t *testing.T) {
	// Env sạch đúng hai chủ shop active, song song gỡ owner của nhau: đúng một thành công.
	e := newSoloEnv(t, "chu-mot@minibox.vn", "chu-hai@minibox.vn")
	ids := soloActorIDs(t, e)
	v1 := e.account(t, ids[0]).Version()
	v2 := e.account(t, ids[1]).Version()
	ctx := e.ownerActorCtx()

	type result struct {
		id  uuid.UUID
		err error
	}
	results := make(chan result, 2)
	for _, tc := range []struct {
		id      uuid.UUID
		version int
	}{{ids[0], v1}, {ids[1], v2}} {
		go func(id uuid.UUID, version int) {
			err := e.change.Handle(ctx, command.ChangeAssignmentsInput{
				AccountID:   id,
				Version:     version,
				Assignments: []domain.Assignment{{RoleCode: "sales"}},
			})
			results <- result{id: id, err: err}
		}(tc.id, tc.version)
	}
	r1, r2 := <-results, <-results

	ok, lastOwner := 0, 0
	for _, r := range []result{r1, r2} {
		switch {
		case r.err == nil:
			ok++
		default:
			var ae *apperr.Error
			if errors.As(r.err, &ae) && ae.Code == "last_owner" {
				lastOwner++
			} else {
				t.Fatalf("lỗi không mong đợi cho %s: %v", r.id, r.err)
			}
		}
	}
	if ok != 1 || lastOwner != 1 {
		t.Fatalf("thành công %d, last_owner %d; muốn 1 và 1", ok, lastOwner)
	}

	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		n, err := e.assignments.ActiveOwners(ctx)
		if err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("ActiveOwners = %d, muốn 1", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rows := e.auditRows(t); len(rows) != 1 || rows[0].Action != app.ActionAssignmentChanged {
		t.Fatalf("audit rows = %+v, muốn 1 assignment_changed", rows)
	}
}
