// Package command chứa use case ghi của identity.
package command

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// LoginInput là thông tin đăng nhập: email hoặc tên đăng nhập, mật khẩu và
// địa chỉ IP của người thử đăng nhập.
type LoginInput struct {
	// Identifier là email (không phân biệt hoa thường, bỏ khoảng trắng hai đầu) hoặc tên đăng nhập.
	Identifier string
	// Password là mật khẩu dạng gốc.
	Password string
	// Address là địa chỉ IP của người thử đăng nhập; rỗng thì bỏ qua giới hạn theo IP.
	Address string
}

// Login đăng nhập bằng mật khẩu và mở phiên mới.
type Login struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	sessions    app.SessionRepository
	hasher      app.PasswordHasher
	issuer      app.TokenIssuer
	clock       app.Clock
	assignments app.AssignmentRepository
	limiter     app.AttemptLimiter
	auditor     app.Auditor
	dummyHash   string
}

// NewLogin tạo Login. Nó băm một mật khẩu ngẫu nhiên làm hash giả cùng tham số hiện hành,
// để đăng nhập với tài khoản không tồn tại vẫn tốn một lần Verify như tài khoản thật.
func NewLogin(ctx context.Context, tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	hasher app.PasswordHasher, issuer app.TokenIssuer, clock app.Clock, assignments app.AssignmentRepository, limiter app.AttemptLimiter, auditor app.Auditor) (*Login, error) {
	b := make([]byte, 32)
	rand.Read(b) // từ Go 1.24 rand.Read không trả lỗi: lỗi hệ thống làm chương trình dừng hẳn.
	dummy, err := hasher.Hash(ctx, base64.RawURLEncoding.EncodeToString(b))
	if err != nil {
		return nil, fmt.Errorf("login: tạo hash giả: %w", err)
	}
	return &Login{tx: tx, accounts: accounts, sessions: sessions, hasher: hasher, issuer: issuer, clock: clock,
		assignments: assignments, limiter: limiter, auditor: auditor, dummyHash: dummy}, nil
}

// Handle kiểm tra mật khẩu và trả cặp token của phiên mới. Email lạ, sai mật khẩu hoặc tài khoản
// không đăng nhập được đều trả domain.ErrInvalidCredentials sau đúng một lần Verify.
// Hash dùng tham số cũ được băm lại bằng tham số hiện hành.
//
// Đếm lần thử sai theo định danh đã chuẩn hóa và theo IP (nếu có): Check
// theo IP và Reserve theo tài khoản chạy trước Verify trong transaction ngắn
// riêng, nên định danh đã bị khóa tạm trả too_many_attempts mà không tốn lần
// Verify nào, giống nhau với email có thật và email lạ; Reserve đếm trước một
// lần thử nên burst song song không vượt quá ngưỡng. Sai thì Fail theo IP
// trong transaction riêng để vẫn được commit dù request trả lỗi; đăng nhập
// đúng Reset chỉ bộ đếm theo tài khoản, không reset theo IP.
//
// Sai mật khẩu của tài khoản có thật ghi một dòng login_failed không người
// thực hiện, đối tượng là tài khoản đó, cùng transaction với Fail theo IP;
// email lạ và mật khẩu đúng nhưng tài khoản bị khóa thì không ghi. Mọi lần
// thử trên tài khoản chưa có mật khẩu (như chưa kích hoạt) đều Verify với
// hash giả và coi như sai mật khẩu nên được ghi. Mật khẩu đúng chưa ghi
// login (ghi khi xong MFA). Nhật ký không chứa mật khẩu.
func (l *Login) Handle(ctx context.Context, in LoginInput) (app.Tokens, error) {
	now := l.clock.Now()
	accountSubject := app.PasswordSubject(normalizeIdentifier(in.Identifier))
	if err := l.reserve(ctx, now, accountSubject, in.Address); err != nil {
		return app.Tokens{}, err
	}

	acc, err := l.lookupAccount(ctx, in.Identifier)
	if err != nil {
		return app.Tokens{}, err
	}

	// Verify ngoài transaction để không giữ kết nối DB trong lúc băm.
	ok, hash, needsRehash, err := l.verifyPassword(ctx, acc, in.Password)
	if err != nil {
		return app.Tokens{}, err
	}
	if acc == nil || !ok || !acc.CanSignIn() {
		var failed *domain.Account
		if acc != nil && !ok {
			failed = acc
		}
		l.fail(ctx, now, in.Address, failed)
		return app.Tokens{}, domain.ErrInvalidCredentials
	}

	tokens, hash, needsRehash, err := l.openSessionWithRetry(ctx, in, acc, hash, needsRehash, now)
	if err != nil {
		return app.Tokens{}, err
	}

	l.reset(ctx, accountSubject)
	if needsRehash {
		l.rehash(ctx, acc.ID(), hash, in.Password)
	}

	return tokens, nil
}

// lookupAccount đọc tài khoản theo định danh đã chuẩn hóa trong một
// transaction ngắn riêng; không thấy tài khoản thì trả nil, nil.
func (l *Login) lookupAccount(ctx context.Context, identifier string) (*domain.Account, error) {
	var acc *domain.Account
	err := l.tx.Do(ctx, func(ctx context.Context) error {
		a, err := l.accounts.ByIdentifier(ctx, normalizeIdentifier(identifier))
		if err != nil {
			return err
		}
		acc = a
		return nil
	})
	if err != nil && !isNotFound(err) {
		return nil, err
	}
	return acc, nil
}

// verifyPassword so mật khẩu đúng một lần ngoài transaction: tài khoản có
// mật khẩu thì so với hash thật, còn lại so với hash giả. Trả kết quả so, hash
// đã dùng và hash có cần băm lại bằng tham số hiện hành không.
func (l *Login) verifyPassword(ctx context.Context, acc *domain.Account, password string) (bool, string, bool, error) {
	hash := l.dummyHash
	if acc != nil && acc.PasswordHash() != "" {
		hash = acc.PasswordHash()
	}
	ok, needsRehash, err := l.hasher.Verify(ctx, hash, password)
	if err != nil {
		return false, hash, false, fmt.Errorf("login: kiểm tra mật khẩu: %w", err)
	}
	return ok, hash, needsRehash, nil
}

// openSessionWithRetry mở phiên mới qua openSession; nếu mật khẩu đổi trong
// lúc Verify thì kiểm tra lại một lần với hash mới rồi thử lại, đổi lần hai
// thì đếm thêm một lần thử sai theo IP rồi từ chối. Trả token, hash cuối cùng
// đã đối chiếu và cờ cần băm lại.
func (l *Login) openSessionWithRetry(ctx context.Context, in LoginInput, acc *domain.Account, hash string, needsRehash bool, now time.Time) (app.Tokens, string, bool, error) {
	session := domain.NewSession(uuid.NewV7(), acc.ID(), l.clock.Now())
	refresh, refreshHash := domain.NewSecret()
	for attempt := 0; ; attempt++ {
		fresh, issued, err := l.openSession(ctx, acc.ID(), hash, session, refresh, refreshHash)
		if err != nil {
			return app.Tokens{}, hash, needsRehash, err
		}
		if fresh.PasswordHash() == hash {
			return issued, hash, needsRehash, nil
		}
		if attempt > 0 {
			l.fail(ctx, now, in.Address, fresh)
			return app.Tokens{}, hash, needsRehash, domain.ErrInvalidCredentials
		}
		hash = fresh.PasswordHash()
		ok, newNeedsRehash, err := l.hasher.Verify(ctx, hash, in.Password)
		if err != nil {
			return app.Tokens{}, hash, needsRehash, fmt.Errorf("login: kiểm tra mật khẩu: %w", err)
		}
		needsRehash = newNeedsRehash
		if !ok {
			l.fail(ctx, now, in.Address, fresh)
			return app.Tokens{}, hash, needsRehash, domain.ErrInvalidCredentials
		}
	}
}

// reserve kiểm tra khóa theo IP và đếm trước một lần thử theo tài khoản
// trong một transaction ngắn riêng: IP hoặc tài khoản còn bị khóa thì trả
// too_many_attempts để Handle dừng trước Verify. Lỗi DB làm đăng nhập trả
// lỗi, không bỏ qua giới hạn.
func (l *Login) reserve(ctx context.Context, now time.Time, account app.AttemptSubject, address string) error {
	return l.tx.Do(ctx, func(ctx context.Context) error {
		if address != "" {
			// shortcut: loạt request song song từ một IP có thể vượt ngưỡng 50, giữ chỗ theo IP khi thấy bị dò nhiều email.
			if err := l.limiter.Check(ctx, now, app.AddressSubject(address)); err != nil {
				return err
			}
		}
		return l.limiter.Reserve(ctx, now, account)
	})
}

// fail ghi thêm một lần thử sai theo IP trong transaction riêng sau Verify để
// bộ đếm vẫn được commit dù request trả lỗi; không có Address thì bỏ qua phần
// đếm theo IP. Khi sai mật khẩu của tài khoản có thật, một dòng login_failed
// không người thực hiện được ghi cùng transaction với Fail, đối tượng là tài
// khoản đó, và không chứa mật khẩu; email lạ và mật khẩu đúng của tài khoản
// không đăng nhập được thì không ghi. Mọi lần thất bại đều mở và commit một
// transaction (kể cả khi không có việc gì để ghi) để hành vi đồng nhất, phần
// chênh do một INSERT được chấp nhận. Context không bị hủy được dùng vì client
// ngắt giữa chừng vẫn phải bị đếm; lỗi khi ghi chỉ log cảnh báo kèm nguyên nhân.
func (l *Login) fail(ctx context.Context, now time.Time, address string, acc *domain.Account) {
	ctx = context.WithoutCancel(ctx)
	if err := l.tx.Do(ctx, func(ctx context.Context) error {
		if address != "" {
			if err := l.limiter.Fail(ctx, now, app.AddressSubject(address)); err != nil {
				return err
			}
		}
		if acc != nil {
			return l.auditor.Write(ctx, audit.Entry{
				Action: app.ActionLoginFailed,
				Target: audit.Party{Kind: "account", ID: acc.ID(), Name: acc.DisplayName()},
			})
		}
		return nil
	}); err != nil {
		slog.WarnContext(ctx, "login: ghi lần thử sai thất bại", "err", err)
	}
}

// reset xóa bộ đếm của đối tượng trong transaction riêng; lỗi khi ghi chỉ log
// cảnh báo kèm nguyên nhân vì Reset chạy trong lúc đăng nhập đã thành công.
// Context không bị hủy được dùng, giống fail.
func (l *Login) reset(ctx context.Context, subject app.AttemptSubject) {
	ctx = context.WithoutCancel(ctx)
	if err := l.tx.Do(ctx, func(ctx context.Context) error {
		return l.limiter.Reset(ctx, subject)
	}); err != nil {
		slog.WarnContext(ctx, "login: đặt lại bộ đếm lần thử sai thất bại", "err", err)
	}
}

// openSession khóa dòng tài khoản trong một transaction rồi chỉ thêm phiên,
// cấp token khi tài khoản vẫn đăng nhập được và còn giữ đúng hash đã kiểm tra.
// Khóa (FOR NO KEY UPDATE qua ForUpdate) được giữ tới hết transaction, nên
// phiên mới được chèn cùng transaction với lần đọc sau khóa: đổi mật khẩu hay
// khóa tài khoản cùng transaction thu hồi mọi phiên không thể xen vào giữa
// lúc đọc và chèn (F-53). Hash khác thì trả tài khoản vừa đọc mà không thêm
// phiên. Cấp token lỗi thì phiên cũng không được lưu.
func (l *Login) openSession(ctx context.Context, id uuid.UUID, verified string, s domain.Session,
	refreshPlain string, tokenHash []byte) (*domain.Account, app.Tokens, error) {
	var fresh *domain.Account
	var tokens app.Tokens
	err := l.tx.Do(ctx, func(ctx context.Context) error {
		a, err := l.accounts.ForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if !a.CanSignIn() {
			return domain.ErrInvalidCredentials
		}
		fresh = a
		if a.PasswordHash() != verified {
			return nil
		}
		if err := l.sessions.Add(ctx, s, tokenHash); err != nil {
			return err
		}
		tokens, err = issueTokens(ctx, l.issuer, l.assignments, a, s, refreshPlain)
		return err
	})
	if isNotFound(err) {
		return nil, app.Tokens{}, domain.ErrInvalidCredentials
	}
	return fresh, tokens, err
}

// rehash băm lại mật khẩu bằng tham số hiện hành trong transaction riêng, chỉ khi tài khoản còn giữ
// đúng hash đã kiểm tra. Lỗi chỉ bỏ qua việc nâng cấp, không làm hỏng lần đăng nhập;
// log cảnh báo chỉ ghi id tài khoản.
func (l *Login) rehash(ctx context.Context, id uuid.UUID, verified, password string) {
	newHash, err := l.hasher.Hash(ctx, password)
	if err == nil {
		err = l.tx.Do(ctx, func(ctx context.Context) error {
			a, err := l.accounts.ByID(ctx, id)
			if err != nil {
				return err
			}
			if a.PasswordHash() != verified {
				return nil // đã đổi hoặc đã nâng cấp ở nơi khác: không ghi đè
			}
			a.SetPasswordHash(newHash, l.clock.Now())
			return l.accounts.Update(ctx, a)
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "login: bỏ qua băm lại mật khẩu", "account_id", id)
	}
}

// normalizeIdentifier chuẩn hóa email; chuỗi không phải email được coi là tên đăng nhập và chỉ bỏ khoảng trắng.
func normalizeIdentifier(raw string) string {
	if email, err := domain.NormalizeEmail(raw); err == nil {
		return email
	}
	return strings.TrimSpace(raw)
}

// isNotFound cho biết err là apperr loại NotFound.
func isNotFound(err error) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Kind == apperr.NotFound
}
