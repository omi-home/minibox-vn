// Package query chứa use case đọc của identity.
package query

import (
	"context"
	"errors"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/domain"
)

var errUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")

// MeOutput là hồ sơ của tài khoản đang đăng nhập.
type MeOutput struct {
	// ID là khóa chính của tài khoản.
	ID uuid.UUID
	// Email là email như người dùng nhập.
	Email string
	// DisplayName là tên hiển thị.
	DisplayName string
	// Kind là loại tài khoản: staff hoặc customer.
	Kind string
}

// Me đọc hồ sơ của tài khoản đang đăng nhập.
type Me struct {
	tx       app.Transactor
	accounts app.AccountRepository
}

// NewMe tạo Me.
func NewMe(tx app.Transactor, accounts app.AccountRepository) *Me {
	return &Me{tx: tx, accounts: accounts}
}

// Handle trả hồ sơ của accountID. Tài khoản không tồn tại hoặc không còn đăng nhập được
// (bị khóa, chưa kích hoạt) trả lỗi unauthorized dù access token còn hạn.
func (m *Me) Handle(ctx context.Context, accountID uuid.UUID) (MeOutput, error) {
	var acc *domain.Account
	err := m.tx.Do(ctx, func(ctx context.Context) error {
		a, err := m.accounts.ByID(ctx, accountID)
		acc = a
		return err
	})
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
		return MeOutput{}, errUnauthorized
	}
	if err != nil {
		return MeOutput{}, err
	}
	if !acc.CanSignIn() {
		return MeOutput{}, errUnauthorized
	}
	return MeOutput{ID: acc.ID(), Email: acc.Email(), DisplayName: acc.DisplayName(), Kind: string(acc.Kind())}, nil
}
