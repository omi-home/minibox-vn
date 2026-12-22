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

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

// LoginInput là thông tin đăng nhập: email hoặc tên đăng nhập, và mật khẩu.
type LoginInput struct {
	// Identifier là email (không phân biệt hoa thường, bỏ khoảng trắng hai đầu) hoặc tên đăng nhập.
	Identifier string
	// Password là mật khẩu dạng gốc.
	Password string
}

// Login đăng nhập bằng mật khẩu và mở phiên mới.
type Login struct {
	tx        app.Transactor
	accounts  app.AccountRepository
	sessions  app.SessionRepository
	hasher    app.PasswordHasher
	issuer    app.TokenIssuer
	clock     app.Clock
	dummyHash string
}

// NewLogin tạo Login. Nó băm một mật khẩu ngẫu nhiên làm hash giả cùng tham số hiện hành,
// để đăng nhập với tài khoản không tồn tại vẫn tốn một lần Verify như tài khoản thật.
func NewLogin(ctx context.Context, tx app.Transactor, accounts app.AccountRepository, sessions app.SessionRepository,
	hasher app.PasswordHasher, issuer app.TokenIssuer, clock app.Clock) (*Login, error) {
	b := make([]byte, 32)
	rand.Read(b) // từ Go 1.24 rand.Read không trả lỗi: lỗi hệ thống làm chương trình dừng hẳn.
	dummy, err := hasher.Hash(ctx, base64.RawURLEncoding.EncodeToString(b))
	if err != nil {
		return nil, fmt.Errorf("login: tạo hash giả: %w", err)
	}
	return &Login{tx: tx, accounts: accounts, sessions: sessions, hasher: hasher, issuer: issuer, clock: clock, dummyHash: dummy}, nil
}

// Handle kiểm tra mật khẩu và trả cặp token của phiên mới. Email lạ, sai mật khẩu hoặc tài khoản
// không đăng nhập được đều trả domain.ErrInvalidCredentials sau đúng một lần Verify.
// Hash dùng tham số cũ được băm lại bằng tham số hiện hành.
func (l *Login) Handle(ctx context.Context, in LoginInput) (app.Tokens, error) {
	var acc *domain.Account
	err := l.tx.Do(ctx, func(ctx context.Context) error {
		a, err := l.accounts.ByIdentifier(ctx, normalizeIdentifier(in.Identifier))
		if err != nil {
			return err
		}
		acc = a
		return nil
	})
	if err != nil && !isNotFound(err) {
		return app.Tokens{}, err
	}

	// Verify ngoài transaction để không giữ kết nối DB trong lúc băm.
	hash := l.dummyHash
	if acc != nil && acc.PasswordHash() != "" {
		hash = acc.PasswordHash()
	}
	ok, needsRehash, err := l.hasher.Verify(ctx, hash, in.Password)
	if err != nil {
		return app.Tokens{}, fmt.Errorf("login: kiểm tra mật khẩu: %w", err)
	}
	if acc == nil || !ok || !acc.CanSignIn() {
		return app.Tokens{}, domain.ErrInvalidCredentials
	}

	now := l.clock.Now()
	session := domain.NewSession(uuid.NewV7(), acc.ID(), now)
	refresh, refreshHash := domain.NewSecret()
	// Mật khẩu đổi trong lúc Verify thì kiểm tra lại một lần với hash mới; đổi lần hai thì từ chối.
	for attempt := 0; ; attempt++ {
		fresh, err := l.openSession(ctx, acc.ID(), hash, session, refreshHash)
		if err != nil {
			return app.Tokens{}, err
		}
		if fresh.PasswordHash() == hash {
			acc = fresh
			break
		}
		if attempt > 0 {
			return app.Tokens{}, domain.ErrInvalidCredentials
		}
		hash = fresh.PasswordHash()
		if ok, needsRehash, err = l.hasher.Verify(ctx, hash, in.Password); err != nil {
			return app.Tokens{}, fmt.Errorf("login: kiểm tra mật khẩu: %w", err)
		}
		if !ok {
			return app.Tokens{}, domain.ErrInvalidCredentials
		}
	}

	if needsRehash {
		l.rehash(ctx, acc.ID(), hash, in.Password)
	}

	access, accessExp, err := l.issuer.Issue(*acc, now)
	if err != nil {
		return app.Tokens{}, fmt.Errorf("login: cấp access token: %w", err)
	}
	return app.Tokens{
		AccessToken: access, AccessTokenExpiresAt: accessExp,
		RefreshToken: refresh, SessionExpiresAt: session.ExpiresAt(),
	}, nil
}

// openSession đọc lại tài khoản trong một transaction và chỉ thêm phiên khi tài khoản vẫn đăng nhập được
// và còn giữ đúng hash đã kiểm tra. Hash khác thì trả tài khoản vừa đọc mà không thêm phiên.
func (l *Login) openSession(ctx context.Context, id uuid.UUID, verified string, s domain.Session, tokenHash []byte) (*domain.Account, error) {
	var fresh *domain.Account
	err := l.tx.Do(ctx, func(ctx context.Context) error {
		a, err := l.accounts.ByID(ctx, id)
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
		return l.sessions.Add(ctx, s, tokenHash)
	})
	if isNotFound(err) {
		return nil, domain.ErrInvalidCredentials
	}
	return fresh, err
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
