package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// lockEnv bọc assignEnv (đã có hai chủ shop active và RoleRepo thật), thêm use case
// LockStaff và Login thật để kiểm "không đăng nhập được" sau khi khóa.
type lockEnv struct {
	*assignEnv
	lock  *command.LockStaff
	login *command.Login
}

var lockNow = time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)

func newLockEnv(t *testing.T) *lockEnv {
	t.Helper()
	s := newAssignEnv(t)
	e := &lockEnv{assignEnv: s}
	e.lock = command.NewLockStaff(e.tx, e.accounts, e.sessions, e.assignments, s.auditor, e.clock)
	issuer := &sessionIssuer{}
	login, err := command.NewLogin(context.Background(), e.tx, e.accounts, e.sessions, store.NewArgon2Hasher(), issuer, e.clock, e.assignments, store.NewAttemptRepo(), s.auditor)
	if err != nil {
		t.Fatal(err)
	}
	e.login = login
	return e
}

// soloLockEnv dùng lại newSoloEnv (env sạch đếm chủ shop chính xác) rồi bọc thêm
// LockStaff và Login thật; ownerIDs là actorIDs của soloEnv, ownerCtx là actorCtx của staffEnv.
type soloLockEnv struct {
	*soloEnv
	lock     *command.LockStaff
	login    *command.Login
	ownerIDs []uuid.UUID
	ownerCtx func(id uuid.UUID) context.Context
}

func newSoloLockEnv(t *testing.T, emails ...string) *soloLockEnv {
	t.Helper()
	s := newSoloEnv(t, emails...)
	e := &soloLockEnv{soloEnv: s, ownerIDs: s.actorIDs}
	// ownerCtx trả context mang chủ shop thật trong DB với đủ quyền (staffEnv.actorCtx).
	e.ownerCtx = func(id uuid.UUID) context.Context {
		return e.actorCtx(id, domain.Permissions()...)
	}
	e.lock = command.NewLockStaff(e.tx, e.accounts, e.sessions, e.assignments, e.auditor, e.clock)
	login, err := command.NewLogin(context.Background(), e.tx, e.accounts, e.sessions, store.NewArgon2Hasher(), &sessionIssuer{}, e.clock, e.assignments, store.NewAttemptRepo(), e.auditor)
	if err != nil {
		t.Fatal(err)
	}
	e.login = login
	return e
}

// signIn băm mật khẩu mẫu vào tài khoản (đặt active) và mở phiên thật, trả refresh token.
func (e *lockEnv) signIn(t *testing.T, id uuid.UUID) string {
	t.Helper()
	h, err := store.NewArgon2Hasher().Hash(context.Background(), "mat-khau-2026!")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE account SET password_hash = $1, status = 'active' WHERE id = $2`, h, id); err != nil {
		t.Fatal(err)
	}
	s := domain.NewSession(uuid.NewV7(), id, e.clock.Now())
	plain, hash := domain.NewSecret()
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		return e.sessions.Add(ctx, s, hash)
	}); err != nil {
		t.Fatal(err)
	}
	return plain
}

// tryLogin đăng nhập bằng mật khẩu mẫu; nil nghĩa là đăng nhập được.
func (e *lockEnv) tryLogin(email string) error {
	_, err := e.login.Handle(context.Background(), command.LoginInput{Identifier: email, Password: "mat-khau-2026!"})
	return err
}

// managerCtx trả context mang người quản lý chỉ có quyền staff.manage ở "*".
func (e *lockEnv) managerCtx() context.Context {
	return currentuser.With(context.Background(), currentuser.User{
		ID:                    e.managerID,
		Kind:                  "staff",
		AuthenticatedAt:       lockNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"*": {domain.PermStaffManage}},
	})
}

// scopedCtx trả context mang người thực hiện chỉ có staff.manage ở kho-hn (wh:kho-hn).
func (e *lockEnv) scopedCtx() context.Context {
	return currentuser.With(context.Background(), currentuser.User{
		ID:                    e.managerID,
		Kind:                  "staff",
		AuthenticatedAt:       lockNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"wh:kho-hn": {domain.PermStaffManage}},
	})
}

func TestLockStaffRevokesSessionsBlocksSignInAuditsLocked(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "khoa@minibox.vn", "Người Bị Khóa", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	_ = e.signIn(t, target)
	sess := e.addSession(t, target)

	if err := e.lock.Lock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Lock: %v", err)
	}

	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusLocked {
		t.Fatalf("status = %s, muốn locked", got.Status())
	}
	if !e.assignEnv.sessionRevoked(t, sess.ID()) {
		t.Fatal("phiên của người bị khóa không bị thu hồi")
	}
	if err := e.tryLogin("khoa@minibox.vn"); err == nil {
		t.Fatal("đăng nhập được sau khi bị khóa")
	} else {
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid_credentials" {
			t.Fatalf("lỗi đăng nhập sau khóa = %v, muốn invalid_credentials", err)
		}
	}

	rows := e.assignEnv.auditRows(t)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1 staff_locked: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Action != app.ActionStaffLocked || r.TargetKind != "account" || r.TargetID != target ||
		r.TargetName != "Người Bị Khóa" || !equalStrings(r.Before, []string{"active"}) ||
		!equalStrings(r.After, []string{"locked"}) {
		t.Fatalf("audit row = %+v, muốn staff_locked target %s before [active] after [locked]", r, target)
	}
	if r.ActorID == nil || *r.ActorID != e.assignEnv.ownerID {
		t.Fatalf("ActorID = %v, muốn %s", r.ActorID, e.assignEnv.ownerID)
	}
}

func TestLockStaffUnlockAuditsUnlockedAndSignInAgain(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "mo@minibox.vn", "Người Được Mở", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	_ = e.signIn(t, target)

	if err := e.lock.Lock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if err := e.lock.Unlock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Unlock: %v", err)
	}

	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("status sau mở khóa (có hash) = %s, muốn active", got.Status())
	}
	if err := e.tryLogin("mo@minibox.vn"); err != nil {
		t.Fatalf("đăng nhập sau mở khóa: %v", err)
	}

	rows := e.assignEnv.auditRows(t)
	if len(rows) != 2 {
		t.Fatalf("audit rows = %d, muốn 2 (locked + unlocked): %+v", len(rows), rows)
	}
	r := rows[1]
	if r.Action != app.ActionStaffUnlocked || r.TargetID != target ||
		!equalStrings(r.Before, []string{"locked"}) || !equalStrings(r.After, []string{"active"}) {
		t.Fatalf("unlock audit = %+v, muốn staff_unlocked before [locked] after [active]", r)
	}
}

func TestLockStaffLastOwnerRejected(t *testing.T) {
	e := newSoloLockEnv(t, "chu-duy-nhat@minibox.vn")
	id := e.ownerIDs[0]
	if n := e.assignEnv.activeOwners(t); n != 1 {
		t.Fatalf("ActiveOwners khởi đầu = %d, muốn 1", n)
	}

	err := e.lock.Lock(e.ownerCtx(id), id)
	wantCode(t, err, "last_owner")
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind != apperr.Conflict {
		t.Fatalf("last_owner phải là Conflict, nhận %v", err)
	}
	if got := e.assignEnv.account(t, id); got.Status() != domain.StatusActive {
		t.Fatalf("status = %s, muốn vẫn active khi bị chặn last_owner", got.Status())
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi khi bị chặn", len(rows))
	}
}

func TestLockStaffConcurrentOwnersExactlyOneSucceeds(t *testing.T) {
	e := newSoloLockEnv(t, "chu-mot@minibox.vn", "chu-hai@minibox.vn")
	id1, id2 := e.ownerIDs[0], e.ownerIDs[1]
	ctx := e.ownerCtx(id1)

	type result struct {
		id  uuid.UUID
		err error
	}
	results := make(chan result, 2)
	for _, cid := range []uuid.UUID{id1, id2} {
		go func(id uuid.UUID) {
			results <- result{id: id, err: e.lock.Lock(ctx, id)}
		}(cid)
	}
	r1, r2 := <-results, <-results

	ok, lastOwner := 0, 0
	for _, r := range []result{r1, r2} {
		switch {
		case r.err == nil:
			ok++
		default:
			code, _, isApperr := apperrOf(r.err)
			if isApperr && code == "last_owner" {
				lastOwner++
			} else {
				t.Fatalf("lỗi không mong đợi cho %s: %v", r.id, r.err)
			}
		}
	}
	if ok != 1 || lastOwner != 1 {
		t.Fatalf("thành công %d, last_owner %d; muốn đúng 1 và 1", ok, lastOwner)
	}
	locked := 0
	for _, id := range []uuid.UUID{id1, id2} {
		if e.assignEnv.account(t, id).Status() == domain.StatusLocked {
			locked++
		}
	}
	if locked != 1 {
		t.Fatalf("số chủ shop bị khóa = %d, muốn đúng 1 (vẫn còn một chủ shop active)", locked)
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 1 || rows[0].Action != app.ActionStaffLocked {
		t.Fatalf("audit rows = %+v, muốn đúng 1 staff_locked", rows)
	}
}

func TestLockStaffPrivilegeExceededForOwnerTargetWhenManager(t *testing.T) {
	e := newLockEnv(t)
	// Manager chỉ có PermStaffManage toàn hệ thống; khóa chủ shop (6 quyền) phải bị privilege_exceeded.
	err := e.lock.Lock(e.managerCtx(), e.assignEnv.ownerID)
	wantCode(t, err, "privilege_exceeded")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}
	if got := e.assignEnv.account(t, e.assignEnv.ownerID); got.Status() != domain.StatusActive {
		t.Fatalf("status chủ shop = %s, muốn vẫn active khi manager khóa vượt quyền", got.Status())
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestLockStaffPrivilegeExceededWhenScopedOnly(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "phamvi@minibox.vn", "Người Phạm Vi", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "technical"}})
	err := e.lock.Lock(e.scopedCtx(), target)
	wantCode(t, err, "privilege_exceeded")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}
	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("status = %s, muốn vẫn active", got.Status())
	}
}

func TestLockStaffSecondLockAccountState(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "hai-lan@minibox.vn", "Người Hai Lần", domain.StatusActive, nil)

	if err := e.lock.Lock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Lock lần một: %v", err)
	}
	err := e.lock.Lock(e.ownerCtx(), target)
	wantCode(t, err, "account_state_invalid")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Conflict {
		t.Fatalf("khóa lần hai phải là Conflict account_state_invalid, nhận %v", err)
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1 (chỉ lần khóa thành công đầu)", len(rows))
	}
}

func TestLockStaffUnlockPendingWithPasswordGoesActive(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "pending-co-hash@minibox.vn", "Pending Có Hash", domain.StatusPending, nil)
	if _, err := e.pool.Exec(context.Background(), `UPDATE account SET password_hash = 'hash' WHERE id = $1`, target); err != nil {
		t.Fatal(err)
	}
	if err := e.lock.Lock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Lock pending: %v", err)
	}
	if err := e.lock.Unlock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Unlock pending có hash: %v", err)
	}
	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("status = %s, muốn active (pending có hash)", got.Status())
	}
	rows := e.assignEnv.auditRows(t)
	if len(rows) != 2 {
		t.Fatalf("audit rows = %d, muốn 2", len(rows))
	}
	if rows[1].Action != app.ActionStaffUnlocked || !equalStrings(rows[1].Before, []string{"locked"}) ||
		!equalStrings(rows[1].After, []string{"active"}) {
		t.Fatalf("unlock audit = %+v, muốn unlocked [locked]->[active]", rows[1])
	}
}

func TestLockStaffUnlockPendingWithoutPasswordGoesPending(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "pending-khong-hash@minibox.vn", "Pending Không Hash", domain.StatusPending, nil)

	if err := e.lock.Lock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Lock pending không hash: %v", err)
	}
	if err := e.lock.Unlock(e.ownerCtx(), target); err != nil {
		t.Fatalf("Unlock pending không hash: %v", err)
	}
	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusPending {
		t.Fatalf("status = %s, muốn pending (chưa có hash)", got.Status())
	}
	rows := e.assignEnv.auditRows(t)
	if len(rows) != 2 {
		t.Fatalf("audit rows = %d, muốn 2", len(rows))
	}
	if rows[0].Action != app.ActionStaffLocked || !equalStrings(rows[0].Before, []string{"pending"}) ||
		!equalStrings(rows[0].After, []string{"locked"}) {
		t.Fatalf("lock audit = %+v, muốn locked [pending]->[locked]", rows[0])
	}
	if rows[1].Action != app.ActionStaffUnlocked || !equalStrings(rows[1].Before, []string{"locked"}) ||
		!equalStrings(rows[1].After, []string{"pending"}) {
		t.Fatalf("unlock audit = %+v, muốn unlocked [locked]->[pending]", rows[1])
	}
}

func TestLockStaffUnlockPrivilegeExceededForOwnerWhenManager(t *testing.T) {
	e := newLockEnv(t)
	// OwnerId là chủ shop active thứ hai trong assignEnv; khóa nó bằng ownerCtx rồi
	// manager chỉ có PermStaffManage toàn hệ thống mở khóa phải bị privilege_exceeded.
	if err := e.lock.Lock(e.ownerCtx(), e.assignEnv.ownerID); err != nil {
		t.Fatalf("Lock chủ shop bằng owner: %v", err)
	}
	before := e.assignEnv.auditRows(t)

	err := e.lock.Unlock(e.managerCtx(), e.assignEnv.ownerID)
	wantCode(t, err, "privilege_exceeded")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}
	if got := e.assignEnv.account(t, e.assignEnv.ownerID); got.Status() != domain.StatusLocked {
		t.Fatalf("status chủ shop = %s, muốn vẫn locked khi manager mở khóa vượt quyền", got.Status())
	}
	after := e.assignEnv.auditRows(t)
	if len(after) != len(before) {
		t.Fatalf("audit rows = %d trước %d, muốn không ghi thêm khi bị từ chối: %+v", len(after), len(before), after)
	}
}

func TestLockStaffUnlockActiveAccountState(t *testing.T) {
	e := newLockEnv(t)
	target := e.addStaff(t, "unlock-active@minibox.vn", "Người Đang Hoạt Động", domain.StatusActive, nil)

	err := e.lock.Unlock(e.ownerCtx(), target)
	wantCode(t, err, "account_state_invalid")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.Conflict {
		t.Fatalf("mở khóa tài khoản active phải là Conflict account_state_invalid, nhận %v", err)
	}
	if got := e.assignEnv.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("status = %s, muốn vẫn active (không đổi gì)", got.Status())
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi khi bị từ chối", len(rows))
	}
}

func TestLockStaffNotFoundAndUnauthorized(t *testing.T) {
	e := newLockEnv(t)
	err := e.lock.Lock(e.ownerCtx(), uuid.NewV7())
	wantCode(t, err, "not_found")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
		t.Fatalf("id lạ phải là NotFound, nhận %v", err)
	}
	err = e.lock.Unlock(e.ownerCtx(), uuid.NewV7())
	wantCode(t, err, "not_found")

	target := e.addStaff(t, "ton-tai2@minibox.vn", "Người Tồn Tại 2", domain.StatusActive, nil)
	err = e.lock.Lock(context.Background(), target)
	wantCode(t, err, "unauthorized")
	var ae2 *apperr.Error
	if !errors.As(err, &ae2) || ae2.Kind != apperr.Unauthorized {
		t.Fatalf("không có người thực hiện phải là Unauthorized, nhận %v", err)
	}
}

func TestLockStaffCustomerIsNotFound(t *testing.T) {
	e := newLockEnv(t)
	customer := e.addCustomer(t, "khach-lock@minibox.vn", "Khách Bị Khóa")

	err := e.lock.Lock(e.ownerCtx(), customer)
	wantCode(t, err, "not_found")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound {
		t.Fatalf("khách phải trả NotFound như tài khoản không tồn tại, nhận %v", err)
	}
	if got := e.assignEnv.account(t, customer); got.Status() != domain.StatusActive {
		t.Fatalf("status khách = %s, muốn giữ active (không đổi gì)", got.Status())
	}
	if rows := e.assignEnv.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}
