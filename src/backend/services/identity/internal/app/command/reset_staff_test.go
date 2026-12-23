package command_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

// resetEnv bọc assignEnv, thêm use case ResetStaff, MFARepo thật và Login thật
// (dùng để kiểm mật khẩu cũ sau khi cấp lại link).
type resetEnv struct {
	*assignEnv
	reset *command.ResetStaff
	mfa   *store.MFARepo
	login *command.Login
}

func newResetEnv(t *testing.T) *resetEnv {
	t.Helper()
	s := newAssignEnv(t)
	cipher, err := store.NewSecretCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	mfaRepo := store.NewMFARepo(cipher)
	login, err := command.NewLogin(context.Background(), s.tx, s.accounts, s.sessions,
		s.hasher, &sessionIssuer{}, s.clock, s.assignments, store.NewAttemptRepo(), audit.Writer{})
	if err != nil {
		t.Fatal(err)
	}
	e := &resetEnv{assignEnv: s, mfa: mfaRepo, login: login}
	e.reset = command.NewResetStaff(s.tx, s.accounts, s.sessions, mfaRepo, s.assignments, s.auditor, s.clock)
	return e
}

// addConfirmedMFA thêm credential đã xác nhận kèm 10 mã khôi phục cho accountID.
func (e *resetEnv) addConfirmedMFA(t *testing.T, accountID uuid.UUID) {
	t.Helper()
	now := e.clock.Now()
	secret := domain.NewTOTPSecret()
	cred := domain.NewTOTPCredential(uuid.NewV7(), accountID, secret, now)
	if err := cred.Confirm(domain.TOTPCode(secret, now.Unix()/30), now); err != nil {
		t.Fatal(err)
	}
	_, hashes := domain.NewRecoveryCodes()
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		if err := e.mfa.AddIfAbsent(ctx, cred); err != nil {
			return err
		}
		return e.mfa.ReplaceRecoveryCodes(ctx, accountID, hashes, now)
	}); err != nil {
		t.Fatal(err)
	}
}

// freshActivation chèn thêm một token kích hoạt chưa dùng, trả token dạng gốc;
// chỉ là helper để kiểm DeleteActivations của ResetStaff, không mô phỏng hành vi thật.
func (e *resetEnv) freshActivation(t *testing.T, accountID uuid.UUID) string {
	t.Helper()
	plain, hash := domain.NewSecret()
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		return e.accounts.AddActivation(ctx, domain.NewActivationToken(uuid.NewV7(), accountID, hash, e.clock.Now()))
	}); err != nil {
		t.Fatal(err)
	}
	return plain
}

// addLockedStaff thêm nhân viên đã khóa còn giữ mật khẩu, trả id.
func (e *resetEnv) addLockedStaff(t *testing.T, email, display string, assignments []domain.Assignment) uuid.UUID {
	t.Helper()
	now := e.clock.Now()
	id := uuid.NewV7()
	acc := domain.RestoreAccount(id, domain.KindStaff, email, email, nil, display, "hash-cu", domain.StatusLocked, 1, now, now)
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		if err := e.accounts.Add(ctx, acc); err != nil {
			return err
		}
		if len(assignments) > 0 {
			return e.assignments.Replace(ctx, id, assignments, now)
		}
		return nil
	}); err != nil {
		t.Fatalf("tạo nhân viên bị khóa %s: %v", email, err)
	}
	return id
}

// mfaState đếm credential và mã khôi phục của tài khoản bằng kết nối riêng.
func (e *resetEnv) mfaState(t *testing.T, accountID uuid.UUID) (cred, recovery int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM totp_credential WHERE account_id = $1),
		(SELECT count(*) FROM recovery_code WHERE account_id = $1)`, accountID).Scan(&cred, &recovery); err != nil {
		t.Fatal(err)
	}
	return cred, recovery
}

// sessionState đếm tổng số phiên và số phiên chưa thu hồi của tài khoản.
func (e *resetEnv) sessionState(t *testing.T, accountID uuid.UUID) (total, live int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT
		count(*), count(*) FILTER (WHERE revoked_at IS NULL)
		FROM refresh_session WHERE account_id = $1`, accountID).Scan(&total, &live); err != nil {
		t.Fatal(err)
	}
	return total, live
}

// wantActiveStaffWithMFA tạo nhân viên active đã kích hoạt (mật khẩu strongPassword),
// có MFA đã xác nhận, hai phiên và một link kích hoạt chưa dùng; trả id, link dạng gốc
// đó và hai phiên.
func (e *resetEnv) wantActiveStaffWithMFA(t *testing.T) (uuid.UUID, string, uuid.UUID, uuid.UUID) {
	t.Helper()
	out, err := e.createStaff.Handle(e.ownerCtx(), command.CreateStaffInput{
		DisplayName: "Nhân Viên Cũ", Email: "cu@minibox.vn", Assignments: warehouseAssignments(),
	})
	if err != nil {
		t.Fatalf("tạo nhân viên: %v", err)
	}
	if err := e.activate.Handle(context.Background(), command.ActivateInput{Token: out.ActivationToken, Password: strongPassword}); err != nil {
		t.Fatalf("kích hoạt: %v", err)
	}
	e.addConfirmedMFA(t, out.ID)
	s1 := e.addSession(t, out.ID)
	s2 := e.addSession(t, out.ID)
	oldLink := e.freshActivation(t, out.ID)
	return out.ID, oldLink, s1.ID(), s2.ID()
}

func TestResetStaffActiveInvalidatesEverything(t *testing.T) {
	e := newResetEnv(t)
	target, oldLink, s1, s2 := e.wantActiveStaffWithMFA(t)
	before := e.account(t, target)
	if before.Status() != domain.StatusActive || before.PasswordHash() == "" {
		t.Fatalf("tài khoản khởi đầu = %s, muốn active có mật khẩu", before.Status())
	}
	if cred, recovery := e.mfaState(t, target); cred != 1 || recovery != 10 {
		t.Fatalf("MFA khởi đầu = %d credential, %d mã khôi phục; muốn 1 và 10", cred, recovery)
	}
	if total, live := e.sessionState(t, target); total != 2 || live != 2 {
		t.Fatalf("phiên khởi đầu = %d tổng, %d chưa thu hồi; muốn 2 và 2", total, live)
	}

	out, err := e.reset.Handle(e.ownerCtx(), target)
	if err != nil {
		t.Fatalf("ResetStaff: %v", err)
	}
	if out.ActivationToken == "" || out.ActivationToken == oldLink {
		t.Fatalf("token mới = %q, muốn token mới khác link cũ", out.ActivationToken)
	}

	// Tài khoản về pending, mật khẩu cũ bị xóa, phân công giữ nguyên.
	got := e.account(t, target)
	if got.Status() != domain.StatusPending || got.PasswordHash() != "" || got.CanSignIn() {
		t.Fatalf("sau cấp lại: status %s hash %q CanSignIn %v; muốn pending, mật khẩu rỗng, không đăng nhập được",
			got.Status(), got.PasswordHash(), got.CanSignIn())
	}
	if got.Version() != before.Version()+1 {
		t.Fatalf("version = %d, muốn %d", got.Version(), before.Version()+1)
	}
	if grants := e.grants(t, target); len(grants) != 1 || grants[0].RoleCode != "warehouse" {
		t.Fatalf("grants = %+v, muốn giữ warehouse", grants)
	}

	// Link cũ hỏng; mật khẩu cũ không đăng nhập được khi còn pending.
	wantCode(t, e.activate.Handle(context.Background(), command.ActivateInput{Token: oldLink, Password: strongPassword}), "activation_link_invalid")
	_, err = e.login.Handle(context.Background(), command.LoginInput{Identifier: "cu@minibox.vn", Password: strongPassword})
	wantCode(t, err, "invalid_credentials")

	// MFA bị xóa cả credential lẫn mã khôi phục.
	if cred, recovery := e.mfaState(t, target); cred != 0 || recovery != 0 {
		t.Fatalf("MFA sau cấp lại = %d credential, %d mã khôi phục; muốn đều 0", cred, recovery)
	}
	err = e.tx.Do(context.Background(), func(ctx context.Context) error {
		_, err := e.mfa.ForUpdate(ctx, target)
		return err
	})
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.NotFound {
		t.Fatalf("đọc credential sau cấp lại phải NotFound, nhận %v", err)
	}

	// Mọi phiên bị thu hồi, không bị xóa.
	if total, live := e.sessionState(t, target); total != 2 || live != 0 {
		t.Fatalf("phiên sau cấp lại = %d tổng, %d chưa thu hồi; muốn 2 và 0", total, live)
	}
	if !e.sessionRevoked(t, s1) || !e.sessionRevoked(t, s2) {
		t.Fatal("một phiên chưa bị thu hồi")
	}

	// Nhật ký: đúng một link_issued nhắm vào tài khoản, token không có trong nhật ký.
	rows := e.auditRows(t)
	issued := 0
	for _, r := range rows {
		if r.Action == app.ActionLinkIssued {
			issued++
			if r.TargetKind != "account" || r.TargetID != target || r.TargetName != "Nhân Viên Cũ" {
				t.Fatalf("link_issued = %+v, muốn target %s", r, target)
			}
			if r.ActorID == nil || *r.ActorID != e.ownerID {
				t.Fatalf("ActorID = %v, muốn %s", r.ActorID, e.ownerID)
			}
			for _, v := range append(append([]string{}, r.Before...), r.After...) {
				if strings.Contains(v, out.ActivationToken) {
					t.Fatal("nhật ký chứa token kích hoạt")
				}
			}
			if r.TraceID != nil && strings.Contains(*r.TraceID, out.ActivationToken) {
				t.Fatal("trace_id chứa token kích hoạt")
			}
		}
	}
	if issued != 1 {
		t.Fatalf("số dòng link_issued = %d, muốn đúng 1 (mọi dòng: %+v)", issued, rows)
	}

	// Link mới kích hoạt được bằng mật khẩu mới; mật khẩu cũ vẫn không dùng được,
	// mật khẩu mới đăng nhập được.
	const newPassword = "mat-khau-moi-rat-dai-2026"
	if err := e.activate.Handle(context.Background(), command.ActivateInput{Token: out.ActivationToken, Password: newPassword}); err != nil {
		t.Fatalf("link mới phải dùng được: %v", err)
	}
	_, err = e.login.Handle(context.Background(), command.LoginInput{Identifier: "cu@minibox.vn", Password: strongPassword})
	wantCode(t, err, "invalid_credentials")
	if _, err := e.login.Handle(context.Background(), command.LoginInput{Identifier: "cu@minibox.vn", Password: newPassword}); err != nil {
		t.Fatalf("đăng nhập bằng mật khẩu mới phải đạt: %v", err)
	}
}

func TestResetStaffPendingReissuesLink(t *testing.T) {
	e := newResetEnv(t)
	created, err := e.createStaff.Handle(e.ownerCtx(), command.CreateStaffInput{
		DisplayName: "Người Pending", Email: "pending@minibox.vn", Assignments: warehouseAssignments(),
	})
	if err != nil {
		t.Fatalf("tạo nhân viên: %v", err)
	}

	out, err := e.reset.Handle(e.ownerCtx(), created.ID)
	if err != nil {
		t.Fatalf("ResetStaff pending: %v", err)
	}
	if out.ActivationToken == "" || out.ActivationToken == created.ActivationToken {
		t.Fatal("token mới phải khác token cũ")
	}
	wantCode(t, e.activate.Handle(context.Background(), command.ActivateInput{Token: created.ActivationToken, Password: strongPassword}), "activation_link_invalid")
	if got := e.account(t, created.ID); got.Status() != domain.StatusPending || got.PasswordHash() != "" {
		t.Fatalf("sau cấp lại: status %s hash %q; muốn pending không mật khẩu", got.Status(), got.PasswordHash())
	}
	if err := e.activate.Handle(context.Background(), command.ActivateInput{Token: out.ActivationToken, Password: strongPassword}); err != nil {
		t.Fatalf("link mới phải dùng được: %v", err)
	}
	rows := e.auditRows(t)
	issued, createdRows := 0, 0
	for _, r := range rows {
		switch r.Action {
		case app.ActionLinkIssued:
			issued++
		case app.ActionStaffCreated:
			createdRows++
		}
	}
	if issued != 1 || createdRows != 1 {
		t.Fatalf("link_issued = %d, staff_created = %d; muốn mỗi loại 1", issued, createdRows)
	}
}

func TestResetStaffLastActiveOwner(t *testing.T) {
	// Env sạch đúng một chủ shop active, cũng là đối tượng bị cấp lại link.
	e := newSoloEnv(t, "chu-cuoi@minibox.vn")
	cipher, err := store.NewSecretCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	reset := command.NewResetStaff(e.tx, e.accounts, e.sessions, store.NewMFARepo(cipher),
		e.assignments, e.auditor, e.clock)
	target := e.actorID()
	version := e.account(t, target).Version()
	if n := e.activeOwners(t); n != 1 {
		t.Fatalf("ActiveOwners khởi đầu = %d, muốn 1", n)
	}

	_, err = reset.Handle(e.ownerActorCtx(), target)
	wantCode(t, err, "last_owner")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("last_owner phải là Conflict, nhận %v", err)
	}
	got := e.account(t, target)
	if got.Status() != domain.StatusActive || got.PasswordHash() != "hash" || got.Version() != version {
		t.Fatalf("tài khoản bị đổi dù bị chặn: status %s hash %q version %d", got.Status(), got.PasswordHash(), got.Version())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestResetStaffNonOwnerCannotResetOwner(t *testing.T) {
	e := newResetEnv(t)
	// Chủ shop thứ hai đang hoạt động để không vướng last_owner: đích là chủ shop,
	// người thực hiện chỉ có quyền tạo nhân viên.
	target := e.addStaff(t, "chu-hai@minibox.vn", "Chủ Hai", domain.StatusActive,
		[]domain.Assignment{{RoleCode: domain.OwnerRole}})
	e.addConfirmedMFA(t, target)
	sess := e.addSession(t, target)
	before := e.account(t, target)

	ctx := e.actorCtx(e.managerID, domain.PermStaffManage)
	_, err := e.reset.Handle(ctx, target)
	wantCode(t, err, "privilege_exceeded")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}

	got := e.account(t, target)
	if got.Status() != before.Status() || got.PasswordHash() != before.PasswordHash() || got.Version() != before.Version() {
		t.Fatalf("tài khoản bị đổi dù thiếu quyền: status %s hash %q version %d",
			got.Status(), got.PasswordHash(), got.Version())
	}
	if cred, recovery := e.mfaState(t, target); cred != 1 || recovery != 10 {
		t.Fatalf("MFA bị đổi dù thiếu quyền: %d credential, %d mã khôi phục", cred, recovery)
	}
	if e.sessionRevoked(t, sess.ID()) {
		t.Fatal("phiên bị thu hồi dù thiếu quyền")
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestResetStaffCustomerOrUnknownIsNotFound(t *testing.T) {
	e := newResetEnv(t)
	customer := e.addCustomer(t, "khach@minibox.vn", "Khách Hàng")
	custVersion := e.account(t, customer).Version()

	_, err := e.reset.Handle(e.ownerCtx(), customer)
	wantCode(t, err, "not_found")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.NotFound {
		t.Fatalf("khách phải trả NotFound như tài khoản không tồn tại, nhận %v", err)
	}
	_, err = e.reset.Handle(e.ownerCtx(), uuid.NewV7())
	wantCode(t, err, "not_found")

	target := e.addStaff(t, "ton-tai@minibox.vn", "Người Tồn Tại", domain.StatusActive, nil)
	_, err = e.reset.Handle(context.Background(), target)
	wantCode(t, err, "unauthorized")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Unauthorized {
		t.Fatalf("không có người thực hiện phải là Unauthorized, nhận %v", err)
	}

	if got := e.account(t, customer); got.Version() != custVersion {
		t.Fatalf("version khách = %d, muốn giữ %d (không đổi gì)", got.Version(), custVersion)
	}
	if got := e.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("tài khoản bị đổi dù không có người thực hiện: %s", got.Status())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

func TestResetStaffLockedIsAccountState(t *testing.T) {
	e := newResetEnv(t)
	target := e.addLockedStaff(t, "bi-khoa@minibox.vn", "Người Bị Khóa",
		[]domain.Assignment{{RoleCode: "warehouse"}})
	before := e.account(t, target)

	_, err := e.reset.Handle(e.ownerCtx(), target)
	wantCode(t, err, "account_state_invalid")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("account_state_invalid phải là Conflict, nhận %v", err)
	}
	got := e.account(t, target)
	if got.Status() != domain.StatusLocked || got.PasswordHash() != before.PasswordHash() || got.Version() != before.Version() {
		t.Fatalf("tài khoản bị đổi dù đã khóa: status %s hash %q version %d",
			got.Status(), got.PasswordHash(), got.Version())
	}
	if rows := e.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không ghi", len(rows))
	}
}

// waitAccountLockWaiter chờ có kết nối đang chờ khóa hàng trên dòng account,
// dùng pool trực tiếp như các test song song khác; không dùng Sleep để đồng bộ.
func (e *resetEnv) waitAccountLockWaiter(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("không có transaction nào chờ khóa dòng tài khoản")
}

func TestResetStaffConcurrentLastOwnersKeepsOne(t *testing.T) {
	// Env sạch đúng hai chủ shop active: hai lần cấp lại link song song cho
	// nhau phải đúng một lần thành công, lần kia last_owner, còn đúng một
	// chủ shop active. Cả hai cùng lấy LockOwnerCreation ở đầu transaction
	// nên chạy tuần tự và lần sau thấy số chủ shop đã giảm.
	e := newSoloEnv(t, "chu-mot@minibox.vn", "chu-hai@minibox.vn")
	cipher, err := store.NewSecretCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	reset := command.NewResetStaff(e.tx, e.accounts, e.sessions, store.NewMFARepo(cipher),
		e.assignments, e.auditor, e.clock)
	ids := soloActorIDs(t, e)
	ctx := e.ownerActorCtx()
	if n := e.activeOwners(t); n != 2 {
		t.Fatalf("ActiveOwners khởi đầu = %d, muốn 2", n)
	}

	type result struct {
		id  uuid.UUID
		err error
	}
	results := make(chan result, 2)
	for _, id := range ids {
		go func(id uuid.UUID) {
			_, err := reset.Handle(ctx, id)
			results <- result{id: id, err: err}
		}(id)
	}
	r1, r2 := <-results, <-results

	ok, lastOwner := 0, 0
	for _, r := range []result{r1, r2} {
		switch {
		case r.err == nil:
			ok++
		default:
			if code, _, ok := apperrOf(r.err); ok && code == "last_owner" {
				lastOwner++
			} else {
				t.Fatalf("lỗi không mong đợi cho %s: %v", r.id, r.err)
			}
		}
	}
	if ok != 1 || lastOwner != 1 {
		t.Fatalf("thành công %d, last_owner %d; muốn 1 và 1", ok, lastOwner)
	}
	if n := e.activeOwners(t); n != 1 {
		t.Fatalf("ActiveOwners cuối = %d, muốn 1", n)
	}
	rows := e.auditRows(t)
	issued := 0
	for _, r := range rows {
		if r.Action == app.ActionLinkIssued {
			issued++
		}
	}
	if issued != 1 {
		t.Fatalf("số dòng link_issued = %d, muốn đúng 1", issued)
	}
}

func TestResetStaffWaitsForChangeAssignmentsGrantingOwner(t *testing.T) {
	// ChangeAssignments đang giữ LockOwnerCreation và giao thêm owner cho
	// đối tượng: ResetStaff của người thiếu quyền phải chờ khóa, rồi thấy
	// quyền owner mới và trả privilege_exceeded, không đổi gì.
	//
	// Khoá được giữ bằng transaction riêng lấy LockOwnerCreation (cùng cơ
	// chế holdOwnerLock trong activate_test) để xếp hàng ChangeAssignments
	// trước rồi ResetStaff sau; khi nhả khoá, ChangeAssignments commit việc
	// giao owner trước và ResetStaff đọc phân công đã commit đó.
	e := newResetEnv(t)
	target := e.addStaff(t, "doi-tuong@minibox.vn", "Đối Tượng", domain.StatusActive,
		[]domain.Assignment{{RoleCode: "warehouse"}})
	version := e.account(t, target).Version()
	release := e.holdOwnerLock(t)

	var changeErr error
	changeDone := make(chan struct{})
	go func() {
		defer close(changeDone)
		changeErr = e.change.Handle(e.ownerCtx(), command.ChangeAssignmentsInput{
			AccountID:   target,
			Version:     version,
			Assignments: []domain.Assignment{{RoleCode: domain.OwnerRole}},
		})
	}()
	e.waitLockWaiters(t, 1, changeDone)

	ctx := e.actorCtx(e.managerID, domain.PermStaffManage)
	var resetErr error
	resetDone := make(chan struct{})
	go func() {
		defer close(resetDone)
		_, resetErr = e.reset.Handle(ctx, target)
	}()
	e.waitLockWaiters(t, 2, resetDone)
	select {
	case <-resetDone:
		t.Fatalf("ResetStaff không được hoàn thành khi đang chờ khoá tạo chủ shop: %v", resetErr)
	default:
	}

	release()
	<-changeDone
	if changeErr != nil {
		t.Fatalf("ChangeAssignments giao owner: %v", changeErr)
	}
	select {
	case <-resetDone:
	case <-time.After(10 * time.Second):
		t.Fatal("ResetStaff không kết thúc sau khi khoá được thả")
	}
	err := resetErr
	wantCode(t, err, "privilege_exceeded")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Forbidden {
		t.Fatalf("privilege_exceeded phải là Forbidden, nhận %v", err)
	}
	if got := e.account(t, target); got.Status() != domain.StatusActive {
		t.Fatalf("tài khoản bị đổi dù thiếu quyền: status %s", got.Status())
	}
	if !domain.IsOwner(e.grants(t, target)) {
		t.Fatal("phân công bị đổi dù ResetStaff bị từ chối")
	}
	for _, r := range e.auditRows(t) {
		if r.Action == app.ActionLinkIssued {
			t.Fatalf("ghi link_issued dù bị từ chối: %+v", r)
		}
	}
}

func TestResetStaffWaitsForEnrollMFAHoldingAccountLock(t *testing.T) {
	// EnrollMFA đang giữ khóa dòng tài khoản: ResetStaff chạy sau phải chờ,
	// rồi xóa credential enroll vừa tạo; cuối cùng không còn credential MFA.
	// Transaction giữ khóa mô phỏng EnrollMFA bằng ForUpdate rồi AddIfAbsent
	// trong cùng transaction, giống TestEnrollMFAResetWhileWaitingLock.
	e := newResetEnv(t)
	target, _, _, _ := e.wantActiveStaffWithMFA(t)
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		return e.mfa.Delete(ctx, target)
	}); err != nil {
		t.Fatal(err)
	}

	held, unlock, doneSignal := make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(doneSignal)
		done <- e.tx.Do(context.Background(), func(ctx context.Context) error {
			acc, err := e.accounts.ForUpdate(ctx, target)
			if err != nil {
				return err
			}
			if !acc.CanSignIn() {
				return apperr.New(apperr.Unauthorized, "unauthorized", "không đăng nhập được")
			}
			close(held)
			<-unlock
			cred := domain.NewTOTPCredential(uuid.NewV7(), target, domain.NewTOTPSecret(), e.clock.Now())
			return e.mfa.AddIfAbsent(ctx, cred)
		})
	}()
	<-held
	var once sync.Once
	release := func() { once.Do(func() { close(unlock); <-doneSignal }) }
	t.Cleanup(release)

	resetDone := make(chan error, 1)
	go func() {
		_, err := e.reset.Handle(e.ownerCtx(), target)
		resetDone <- err
	}()
	e.waitAccountLockWaiter(t)
	select {
	case err := <-resetDone:
		t.Fatalf("ResetStaff không được hoàn thành khi đang chờ khóa dòng: %v", err)
	default:
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-resetDone:
		if err != nil {
			t.Fatalf("ResetStaff sau khi EnrollMFA nhả khóa: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ResetStaff không kết thúc sau khi khóa được thả")
	}
	if cred, _ := e.mfaState(t, target); cred != 0 {
		t.Fatalf("còn %d credential MFA sau cấp lại link, muốn 0", cred)
	}
}

func TestResetStaffWaitsForLoginHoldingAccountLock(t *testing.T) {
	// Login đang giữ khóa dòng tài khoản trong lúc mở phiên: ResetStaff phải
	// chờ, rồi thu hồi mọi phiên sống; cuối cùng không còn phiên chưa thu hồi.
	// Transaction giữ khóa mô phỏng Login.openSession bằng ForUpdate rồi
	// sessions.Add trong cùng transaction.
	e := newResetEnv(t)
	target, _, _, _ := e.wantActiveStaffWithMFA(t)

	held, unlock, doneSignal := make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(doneSignal)
		done <- e.tx.Do(context.Background(), func(ctx context.Context) error {
			acc, err := e.accounts.ForUpdate(ctx, target)
			if err != nil {
				return err
			}
			if !acc.CanSignIn() {
				return apperr.New(apperr.Unauthorized, "unauthorized", "không đăng nhập được")
			}
			close(held)
			<-unlock
			s := domain.NewSession(uuid.NewV7(), target, e.clock.Now())
			_, hash := domain.NewSecret()
			return e.sessions.Add(ctx, s, hash)
		})
	}()
	<-held
	var once sync.Once
	release := func() { once.Do(func() { close(unlock); <-doneSignal }) }
	t.Cleanup(release)

	resetDone := make(chan error, 1)
	go func() {
		_, err := e.reset.Handle(e.ownerCtx(), target)
		resetDone <- err
	}()
	e.waitAccountLockWaiter(t)
	select {
	case err := <-resetDone:
		t.Fatalf("ResetStaff không được hoàn thành khi đang chờ khóa dòng: %v", err)
	default:
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-resetDone:
		if err != nil {
			t.Fatalf("ResetStaff sau khi Login nhả khóa: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ResetStaff không kết thúc sau khi khóa được thả")
	}
	if _, live := e.sessionState(t, target); live != 0 {
		t.Fatalf("còn %d phiên sống sau cấp lại link, muốn 0", live)
	}
	if got := e.account(t, target); got.Status() != domain.StatusPending {
		t.Fatalf("tài khoản sau cấp lại = %s, muốn pending", got.Status())
	}
}
