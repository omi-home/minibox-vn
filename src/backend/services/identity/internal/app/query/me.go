// Package query chứa use case đọc của identity.
package query

import (
	"context"
	"errors"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app"
)

var errUnauthorized = apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")

// MFAStatusReader đọc trạng thái MFA đã xác nhận của tài khoản. Method chạy trong transaction của ctx,
// không khóa dòng và không giải mã secret.
type MFAStatusReader interface {
	// Enabled báo cáo tài khoản đã xác nhận đăng ký MFA.
	Enabled(ctx context.Context, accountID uuid.UUID) (bool, error)
}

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
	// MFAEnabled báo cáo đã có TOTP đã xác nhận.
	MFAEnabled bool
	// Roles là các phân công của tài khoản kèm phạm vi.
	Roles []AssignmentView
}

// Me đọc hồ sơ của tài khoản đang đăng nhập.
type Me struct {
	tx          app.Transactor
	accounts    app.AccountRepository
	mfa         MFAStatusReader
	assignments app.AssignmentRepository
}

// NewMe tạo Me.
func NewMe(tx app.Transactor, accounts app.AccountRepository, mfa MFAStatusReader, assignments app.AssignmentRepository) *Me {
	return &Me{tx: tx, accounts: accounts, mfa: mfa, assignments: assignments}
}

// Handle trả hồ sơ của accountID. Tài khoản không tồn tại hoặc không còn đăng nhập được
// (bị khóa, chưa kích hoạt) trả lỗi unauthorized dù access token còn hạn.
// Quyền không nằm ở đây: API lấy từ access token; Roles chỉ là nhãn phân công kèm phạm vi.
func (m *Me) Handle(ctx context.Context, accountID uuid.UUID) (MeOutput, error) {
	var out MeOutput
	err := m.tx.Do(ctx, func(ctx context.Context) error {
		acc, err := m.accounts.ByID(ctx, accountID)
		if err != nil {
			return err
		}
		if !acc.CanSignIn() {
			return errUnauthorized
		}
		mfaEnabled, err := m.mfa.Enabled(ctx, accountID)
		if err != nil {
			return err
		}
		grants, err := m.assignments.Grants(ctx, accountID)
		if err != nil {
			return err
		}
		roles := make([]AssignmentView, 0, len(grants))
		for _, g := range grants {
			roles = append(roles, AssignmentView{
				RoleCode: g.RoleCode, RoleName: g.RoleName,
				Farms: g.Farms, Warehouses: g.Warehouses,
			})
		}
		out = MeOutput{
			ID: acc.ID(), Email: acc.Email(), DisplayName: acc.DisplayName(), Kind: string(acc.Kind()),
			MFAEnabled: mfaEnabled, Roles: normalizeAssignments(roles),
		}
		return nil
	})
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind == apperr.NotFound {
		return MeOutput{}, errUnauthorized
	}
	if err != nil {
		return MeOutput{}, err
	}
	return out, nil
}
