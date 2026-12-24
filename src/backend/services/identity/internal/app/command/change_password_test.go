package command_test

import (
	"context"
	"testing"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

const (
	changeOldPassword = "mat-khau-cu-2026"
	changeNewPassword = "mat-khau-moi-2026"
)

// changePWEnv dùng sessionEnv có sẵn cộng ChangePassword và Login thật với Argon2 thật:
// chỉ hasher là Argon2 thật để đúng nghĩa "đăng nhập được bằng mật khẩu mới".
type changePWEnv struct {
	*sessionEnv
	change *command.ChangePassword
	login  *command.Login
}

func newChangePWEnv(t *testing.T) *changePWEnv {
	t.Helper()
	e := newSessionEnv(t)
	ctx := context.Background()
	accounts, sessions := store.NewAccountRepo(e.pool), store.NewSessionRepo(e.pool)
	hasher := store.NewArgon2Hasher()
	limiter := store.NewAttemptRepo()
	auditor := audit.Writer{}
	issuer := &sessionIssuer{}
	change := command.NewChangePassword(e.u, accounts, sessions, hasher, limiter, auditor, e.clock)
	login, err := command.NewLogin(ctx, e.u, accounts, sessions, hasher, issuer, e.clock,
		store.NewAssignmentRepo(), limiter, auditor)
	if err != nil {
		t.Fatal(err)
	}
	return &changePWEnv{sessionEnv: e, change: change, login: login}
}

// signInWithHash thêm tài khoản ở trạng thái status với mật khẩu passwordHash và mở một phiên,
// trả refresh token và phiên. Mật khẩu được băm bằng Argon2 thật để Login dùng được.
func (e *changePWEnv) signInWithHash(t *testing.T, status domain.AccountStatus, passwordHash string) (string, domain.Session) {
	t.Helper()
	now := e.clock.Now()
	id := uuid.NewV7()
	a := domain.RestoreAccount(id, domain.KindStaff, id.String()+"@x.vn", id.String()+"@x.vn", nil,
		"Tên", passwordHash, status, 1, now, now)
	s := domain.NewSession(uuid.NewV7(), a.ID(), now)
	plain, hash := domain.NewSecret()
	err := e.u.Do(context.Background(), func(ctx context.Context) error {
		if err := store.NewAccountRepo(e.pool).Add(ctx, a); err != nil {
			return err
		}
		return store.NewSessionRepo(e.pool).Add(ctx, s, hash)
	})
	if err != nil {
		t.Fatal(err)
	}
	return plain, s
}

func (e *changePWEnv) hash(t *testing.T, password string) string {
	t.Helper()
	h, err := store.NewArgon2Hasher().Hash(context.Background(), password)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// byID đọc tài khoản bằng repo thật ngoài transaction của use case (test chỉ đọc).
// AccountRepo.ByID cần transaction của ctx nên bọc trong một Do ngắn.
func (e *changePWEnv) byID(t *testing.T, id uuid.UUID) *domain.Account {
	t.Helper()
	var acc *domain.Account
	if err := e.u.Do(context.Background(), func(ctx context.Context) error {
		var err error
		acc, err = store.NewAccountRepo(e.pool).ByID(ctx, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return acc
}

// changeHookHasher bọc Argon2 thật và chạy hook đúng một lần ở lần Hash đầu tiên
// (tức giữa pha kiểm phiên và pha ghi nhận của ChangePassword), để chèn một việc
// xen vào giữa hai pha. Hash/Verify thật vẫn được dùng.
type changeHookHasher struct {
	inner  *store.Argon2Hasher
	hook   func()
	hooked bool
}

func (h *changeHookHasher) Hash(ctx context.Context, password string) (string, error) {
	if h.hook != nil && !h.hooked {
		h.hooked = true
		h.hook()
	}
	return h.inner.Hash(ctx, password)
}

func (h *changeHookHasher) Verify(ctx context.Context, hash, password string) (bool, bool, error) {
	return h.inner.Verify(ctx, hash, password)
}

// changeWithHasher tạo ChangePassword với hasher cho trước trên cùng DB.
func (e *changePWEnv) changeWithHasher(hasher app.PasswordHasher) *command.ChangePassword {
	return command.NewChangePassword(e.u, store.NewAccountRepo(e.pool), store.NewSessionRepo(e.pool),
		hasher, store.NewAttemptRepo(), audit.Writer{}, e.clock)
}

// passwordSubject là bộ đếm mật khẩu dùng chung của Login cho tài khoản với email đã chuẩn hóa.
func (e *changePWEnv) passwordFailures(t *testing.T, emailNormalized string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT COALESCE((SELECT failure_count FROM attempt_limit WHERE subject = $1), 0)`,
		app.PasswordSubject(emailNormalized).Key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestChangePasswordSuccessChangesPasswordRevokesOthersKeepsCurrent kiểm đúng đường đi
// thành công: mật khẩu mới đăng nhập được, phiên khác bị thu hồi, phiên hiện tại còn,
// ghi password_changed và lưu hash mới; bộ đếm bị Reset.
func TestChangePasswordSuccessChangesPasswordRevokesOthersKeepsCurrent(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	now := e.clock.Now()

	// Tài khoản A với hai phiên: phiên hiện tại và một phiên khác.
	idA := uuid.NewV7()
	emailA := idA.String() + "@x.vn"
	a := domain.RestoreAccount(idA, domain.KindStaff, emailA, emailA, nil, "Tên A", oldHash, domain.StatusActive, 1, now, now)
	current := domain.NewSession(uuid.NewV7(), idA, now)
	other := domain.NewSession(uuid.NewV7(), idA, now)
	currentToken, currentHash := domain.NewSecret()
	_, otherHash := domain.NewSecret()
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		if err := store.NewAccountRepo(e.pool).Add(ctx, a); err != nil {
			return err
		}
		if err := store.NewSessionRepo(e.pool).Add(ctx, current, currentHash); err != nil {
			return err
		}
		return store.NewSessionRepo(e.pool).Add(ctx, other, otherHash)
	}); err != nil {
		t.Fatal(err)
	}

	// Một lần sai của bộ đếm mật khẩu của tài khoản (đúng khóa mà Login dùng):
	// đổi thành công phải Reset bộ đếm này.
	if err := e.u.Do(ctx, func(ctx context.Context) error {
		return store.NewAttemptRepo().Fail(ctx, now, app.PasswordSubject(emailA))
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.passwordFailures(t, emailA); n != 1 {
		t.Fatalf("bộ đếm trước đổi = %d, muốn 1", n)
	}

	err := e.change.Handle(ctx, command.ChangePasswordInput{
		AccountID:    idA,
		RefreshToken: currentToken,
		Current:      changeOldPassword,
		New:          changeNewPassword,
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	// Bộ đếm bị Reset.
	if n := e.passwordFailures(t, emailA); n != 0 {
		t.Fatalf("bộ đếm sau đổi thành công = %d, muốn 0 (Reset)", n)
	}

	// Hash được lưu là hash của mật khẩu mới và khác hash cũ.
	acc := e.byID(t, idA)
	if acc.PasswordHash() == oldHash || acc.PasswordHash() == "" {
		t.Fatalf("hash không đổi: %q", acc.PasswordHash())
	}
	if ok, _, err := store.NewArgon2Hasher().Verify(ctx, acc.PasswordHash(), changeNewPassword); err != nil || !ok {
		t.Fatalf("mật khẩu mới không khớp hash đã lưu: ok=%v err=%v", ok, err)
	}

	// Phiên hiện tại còn, phiên khác bị thu hồi (đọc lại bằng query ngoài transaction).
	if e.revoked(t, current) {
		t.Fatal("phiên hiện tại bị thu hồi, muốn giữ lại")
	}
	if !e.revoked(t, other) {
		t.Fatal("phiên khác không bị thu hồi")
	}

	// Đúng một dòng password_changed trong audit_log, không chứa mật khẩu.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("audit password_changed = %d dòng, muốn 1", n)
	}
	var leak int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE $1 = ANY(before_values || after_values) OR target_name LIKE '%' || $1 || '%'`,
		changeNewPassword).Scan(&leak); err != nil {
		t.Fatal(err)
	}
	if leak != 0 {
		t.Fatal("audit chứa mật khẩu mới")
	}
	// Dòng audit phải nhắm đúng tài khoản đổi mật khẩu, người thực hiện là chính tài khoản đó.
	var actorID, targetID string
	var targetKind, targetName string
	if err := e.pool.QueryRow(ctx, `SELECT COALESCE(actor_account_id::text,''), target_kind, target_id::text, target_name FROM audit_log WHERE action = 'password_changed'`).Scan(&actorID, &targetKind, &targetID, &targetName); err != nil {
		t.Fatal(err)
	}
	if actorID != idA.String() {
		t.Fatalf("actor_account_id = %q, muốn %s", actorID, idA)
	}
	if targetKind != "account" || targetID != idA.String() {
		t.Fatalf("target = %s/%s, muốn account/%s", targetKind, targetID, idA)
	}
	if targetName != "Tên A" {
		t.Fatalf("target_name = %q, muốn Tên A", targetName)
	}

	// Đăng nhập được bằng mật khẩu mới; mật khẩu cũ bị từ chối.
	if _, err := e.login.Handle(ctx, command.LoginInput{Identifier: emailA, Password: changeNewPassword}); err != nil {
		t.Fatalf("đăng nhập bằng mật khẩu mới: %v", err)
	}
	if _, err := e.login.Handle(ctx, command.LoginInput{Identifier: emailA, Password: changeOldPassword}); err == nil {
		t.Fatal("đăng nhập bằng mật khẩu cũ phải bị từ chối")
	}
}

// TestChangePasswordWrongCurrentIsCountedInSharedCounter kiểm mật khẩu hiện tại sai
// trả current_password_invalid, đếm vào bộ đếm mật khẩu dùng chung của tài khoản,
// không đổi mật khẩu, không thu hồi phiên, không ghi audit.
func TestChangePasswordWrongCurrentIsCountedInSharedCounter(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
	// Email đã chuẩn hóa do signInWithHash sinh (id@x.vn); lấy lại từ DB qua phiên.
	accID := s.AccountID()
	var email string
	if err := e.pool.QueryRow(ctx, `SELECT email_normalized FROM account WHERE id = $1`, accID).Scan(&email); err != nil {
		t.Fatal(err)
	}
	err := e.change.Handle(ctx, command.ChangePasswordInput{
		AccountID:    accID,
		RefreshToken: token,
		Current:      "sai-mat-khau-2026",
		New:          changeNewPassword,
	})
	wantErr(t, err, apperr.Validation, "current_password_invalid")

	// Đếm chung bộ đếm mật khẩu của tài khoản: khóa bằng PasswordSubject(email chuẩn hóa).
	if n := e.passwordFailures(t, email); n != 1 {
		t.Fatalf("bộ đếm mật khẩu sau sai hiện tại = %d, muốn 1", n)
	}

	// Không đổi hash, không thu hồi phiên, không ghi nhật ký đổi mật khẩu.
	if saved := e.byID(t, accID); saved.PasswordHash() != oldHash {
		t.Fatal("mật khẩu hiện tại sai vẫn đổi hash")
	}
	if e.revoked(t, s) {
		t.Fatal("mật khẩu hiện tại sai không được thu hồi phiên")
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("mật khẩu sai vẫn ghi %d dòng password_changed", n)
	}

	// Ôm ngưỡng: sai tiếp 4 lần nữa thì bộ đếm đạt ngưỡng và lần kế bị too_many_attempts.
	// Tài khoản còn 1 lần đếm từ trên; tổng 5 lần thì khóa.
	for i := 0; i < 4; i++ {
		_ = e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: accID, RefreshToken: token, Current: "sai-mat-khau-2026", New: changeNewPassword,
		})
	}
	if n := e.passwordFailures(t, email); n != domain.AccountThreshold {
		t.Fatalf("bộ đếm sau 5 lần sai = %d, muốn %d", n, domain.AccountThreshold)
	}
	err = e.change.Handle(ctx, command.ChangePasswordInput{
		AccountID: accID, RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
	})
	wantErr(t, err, apperr.TooManyRequests, "too_many_attempts")
	if verErr := e.pool.QueryRow(ctx, `SELECT count(*) FROM account WHERE id = $1 AND password_hash = $2`, accID, oldHash).Scan(&n); verErr != nil {
		t.Fatal(verErr)
	}
	if n != 1 {
		t.Fatal("bị khóa tạm vẫn không được đổi mật khẩu")
	}
}

// TestChangePasswordWeakNewReturnsCheckPasswordError kiểm mật khẩu mới yếu trả đúng
// mã lỗi của CheckPassword và không đổi gì (không đếm, không hash, không audit).
func TestChangePasswordWeakNewReturnsCheckPasswordError(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
	accID := s.AccountID()
	var email string
	if err := e.pool.QueryRow(ctx, `SELECT email_normalized FROM account WHERE id = $1`, accID).Scan(&email); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		newPassword, want string
	}{
		{"ngan1", "password_too_short"},
		{"password123", "password_too_common"},
	} {
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: accID, RefreshToken: token, Current: changeOldPassword, New: tc.newPassword,
		})
		wantErr(t, err, apperr.Validation, tc.want)
	}

	// Không gì bị đổi: hash cũ, bộ đếm rỗng, phiên còn, không dòng audit.
	if saved := e.byID(t, accID); saved.PasswordHash() != oldHash {
		t.Fatal("mật khẩu mới yếu vẫn đổi hash")
	}
	if n := e.passwordFailures(t, email); n != 0 {
		t.Fatalf("mật khẩu mới yếu bị đếm vào bộ đếm = %d, muốn 0", n)
	}
	if e.revoked(t, s) {
		t.Fatal("mật khẩu mới yếu không được thu hồi phiên")
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("mật khẩu mới yếu ghi %d dòng password_changed", n)
	}
}

// TestChangePasswordOtherAccountsTokenIsSessionExpired kiểm refresh token của người
// khác (kể cả tồn tại thật) trả session_expired và không đổi mật khẩu của ai.
func TestChangePasswordOtherAccountsTokenIsSessionExpired(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	hashA := e.hash(t, changeOldPassword)
	hashB := e.hash(t, changeOldPassword+"-b")
	tokenA, sessA := e.signInWithHash(t, domain.StatusActive, hashA)
	tokenB, sessB := e.signInWithHash(t, domain.StatusActive, hashB)

	// Token của B đặt vào tài khoản A.
	err := e.change.Handle(ctx, command.ChangePasswordInput{
		AccountID: sessA.AccountID(), RefreshToken: tokenB, Current: changeOldPassword, New: changeNewPassword,
	})
	wantErr(t, err, apperr.Unauthorized, "session_expired")

	// Token lạ cũng session_expired.
	err = e.change.Handle(ctx, command.ChangePasswordInput{
		AccountID: sessA.AccountID(), RefreshToken: "khong-co-token-nay", Current: changeOldPassword, New: changeNewPassword,
	})
	wantErr(t, err, apperr.Unauthorized, "session_expired")

	// Không đổi hash của A hay B.
	for accID, want := range map[uuid.UUID]string{sessA.AccountID(): hashA, sessB.AccountID(): hashB} {
		if saved := e.byID(t, accID); saved.PasswordHash() != want {
			t.Fatalf("hash của %s đã đổi", accID)
		}
	}

	// Phiên A vẫn còn.
	_ = tokenA
	if e.revoked(t, sessA) {
		t.Fatal("token của người khác không được thu hồi phiên của A")
	}
	var n int
	if e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n) != nil {
		t.Fatal("đọc audit")
	}
	if n != 0 {
		t.Fatalf("token người khác ghi %d dòng password_changed", n)
	}
}

// TestChangePasswordUnusableSessionIsSessionExpired kiểm thêm các trường hợp
// biên không nằm trong mô tả gốc: phiên đã dùng lại/thu hồi/hết nhàn rỗi và
// tài khoản không đăng nhập được trả session_expired, với mẫu input hợp lệ khác.
func TestChangePasswordUnusableSessionIsSessionExpired(t *testing.T) {
	ctx := context.Background()

	t.Run("token đã dùng sau refresh", func(t *testing.T) {
		e := newChangePWEnv(t)
		oldHash := e.hash(t, changeOldPassword)
		token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
		if _, err := e.refresh.Handle(ctx, token); err != nil {
			t.Fatal(err)
		}
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
		})
		wantErr(t, err, apperr.Unauthorized, "session_expired")
	})

	t.Run("phiên đã thu hồi (logout)", func(t *testing.T) {
		e := newChangePWEnv(t)
		oldHash := e.hash(t, changeOldPassword)
		token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
		if err := e.logout.Handle(ctx, token); err != nil {
			t.Fatal(err)
		}
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
		})
		wantErr(t, err, apperr.Unauthorized, "session_expired")
	})

	t.Run("phiên nghỉ quá lâu", func(t *testing.T) {
		e := newChangePWEnv(t)
		oldHash := e.hash(t, changeOldPassword)
		token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
		e.clock.advance(domain.SessionIdleTimeout)
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
		})
		wantErr(t, err, apperr.Unauthorized, "session_expired")
	})

	t.Run("tài khoản bị khóa", func(t *testing.T) {
		e := newChangePWEnv(t)
		oldHash := e.hash(t, changeOldPassword)
		token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
		if _, err := e.pool.Exec(ctx, `UPDATE account SET status = 'locked' WHERE id = $1`, s.AccountID()); err != nil {
			t.Fatal(err)
		}
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
		})
		wantErr(t, err, apperr.Unauthorized, "session_expired")
	})

	t.Run("AccountID không tồn tại", func(t *testing.T) {
		e := newChangePWEnv(t)
		oldHash := e.hash(t, changeOldPassword)
		token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
		_ = token
		err := e.change.Handle(ctx, command.ChangePasswordInput{
			AccountID: uuid.NewV7(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
		})
		wantErr(t, err, apperr.Unauthorized, "session_expired")
		if e.revoked(t, s) {
			t.Fatal("AccountID lạ không được thu hồi phiên")
		}
	})
}

// TestChangePasswordSessionRevokedBetweenPhases kiểm phiên hiện tại bị thu hồi
// giữa hai pha (sau Reserve/Verify, trước ghi nhận) thì pha ghi nhận trả
// session_expired, mật khẩu không đổi và không ghi nhật ký.
func TestChangePasswordSessionRevokedBetweenPhases(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	token, s := e.signInWithHash(t, domain.StatusActive, oldHash)

	hooked := &changeHookHasher{
		inner: store.NewArgon2Hasher(),
		hook: func() {
			if err := e.logout.Handle(context.Background(), token); err != nil {
				t.Errorf("logout xen: %v", err)
			}
		},
	}
	err := e.changeWithHasher(hooked).Handle(ctx, command.ChangePasswordInput{
		AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
	})
	wantErr(t, err, apperr.Unauthorized, "session_expired")
	if got := e.byID(t, s.AccountID()); got.PasswordHash() != oldHash {
		t.Fatal("phiên bị thu hồi vẫn đổi mật khẩu")
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("phiên bị thu hồi vẫn ghi %d dòng password_changed", n)
	}
}

// TestChangePasswordTokenRotatedBetweenPhases kiểm refresh token bị xoay
// (token cũ thành used) giữa hai pha thì pha ghi nhận trả session_expired
// và mật khẩu không đổi.
func TestChangePasswordTokenRotatedBetweenPhases(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	token, s := e.signInWithHash(t, domain.StatusActive, oldHash)

	hooked := &changeHookHasher{
		inner: store.NewArgon2Hasher(),
		hook: func() {
			if _, err := e.refresh.Handle(context.Background(), token); err != nil {
				t.Errorf("refresh xen: %v", err)
			}
		},
	}
	err := e.changeWithHasher(hooked).Handle(ctx, command.ChangePasswordInput{
		AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
	})
	wantErr(t, err, apperr.Unauthorized, "session_expired")
	if got := e.byID(t, s.AccountID()); got.PasswordHash() != oldHash {
		t.Fatal("token đã xoay vẫn đổi mật khẩu")
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'password_changed'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("token đã xoay vẫn ghi %d dòng password_changed", n)
	}
}

// TestChangePasswordParallelLoginLeavesNoLiveSession kiểm Login bằng mật khẩu
// cũ xen giữa hai pha: lượt đăng nhập chạy xong trước pha ghi nhận thì phiên
// mới của nó bị RevokeAll thu hồi, chỉ còn phiên hiện tại sống.
func TestChangePasswordParallelLoginLeavesNoLiveSession(t *testing.T) {
	e := newChangePWEnv(t)
	ctx := context.Background()
	oldHash := e.hash(t, changeOldPassword)
	token, s := e.signInWithHash(t, domain.StatusActive, oldHash)
	var email string
	if err := e.pool.QueryRow(ctx, `SELECT email_normalized FROM account WHERE id = $1`, s.AccountID()).Scan(&email); err != nil {
		t.Fatal(err)
	}
	before := sessionsCountIfAliveQuery(t, e)

	var loginRefresh string
	hooked := &changeHookHasher{
		inner: store.NewArgon2Hasher(),
		hook: func() {
			toks, err := e.login.Handle(context.Background(), command.LoginInput{Identifier: email, Password: changeOldPassword})
			if err != nil {
				t.Errorf("login xen: %v", err)
				return
			}
			loginRefresh = toks.RefreshToken
		},
	}
	if err := e.changeWithHasher(hooked).Handle(ctx, command.ChangePasswordInput{
		AccountID: s.AccountID(), RefreshToken: token, Current: changeOldPassword, New: changeNewPassword,
	}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if loginRefresh == "" {
		t.Fatal("login xen không mở được phiên")
	}
	// Đếm phiên sống: phiên hiện tại còn, phiên xen bị thu hồi, không còn phiên khác sống.
	if got := sessionsCountIfAliveQuery(t, e); got != before {
		t.Fatalf("số phiên sống = %d, muốn %d (chỉ phiên hiện tại)", got, before)
	}
	if e.revoked(t, s) {
		t.Fatal("phiên hiện tại bị thu hồi")
	}
	// Phiên của login xen phải đã bị thu hồi: refresh bằng nó trả session_expired.
	if _, err := e.refresh.Handle(ctx, loginRefresh); err == nil {
		t.Fatal("phiên login xen còn dùng được sau khi đổi mật khẩu")
	}
}

// sessionsCountIfAliveQuery đếm phiên chưa thu hồi thuộc tài khoản bất kỳ của env.
func sessionsCountIfAliveQuery(t *testing.T, e *changePWEnv) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM refresh_session WHERE revoked_at IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
