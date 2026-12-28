package query

import (
	"context"
	"time"

	"uuid"

	"minibox/services/identity/internal/app"
)

// AssignmentView là một phân công đã chiếu ra DTO đọc.
type AssignmentView struct {
	// RoleCode là mã của vai trò được giao.
	RoleCode string
	// RoleName là tên hiển thị của vai trò.
	RoleName string
	// Farms là các mã trang trại giới hạn phạm vi; rỗng nghĩa là toàn hệ thống.
	Farms []string
	// Warehouses là các mã kho giới hạn phạm vi; rỗng nghĩa là toàn hệ thống.
	Warehouses []string
}

// StaffView là một nhân viên đã chiếu ra DTO đọc kèm phân công và trạng thái MFA.
type StaffView struct {
	// ID là khóa chính của tài khoản.
	ID uuid.UUID
	// DisplayName là tên hiển thị.
	DisplayName string
	// Email là email như người dùng nhập.
	Email string
	// Status là trạng thái tài khoản: pending, active hoặc locked.
	Status string
	// MFAEnabled báo cáo đã có TOTP đã xác nhận.
	MFAEnabled bool
	// LastSignInAt là thời điểm tạo phiên mới nhất có mfa; nil khi chưa từng đăng nhập sau MFA.
	LastSignInAt *time.Time
	// Version là số phiên bản để khóa lạc quan.
	Version int
	// LastActiveOwner báo cáo đây là chủ shop đang hoạt động cuối cùng (toàn hệ thống, trạng thái active).
	LastActiveOwner bool
	// Assignments là các phân công của nhân viên theo thứ tự vai trò.
	Assignments []AssignmentView
}

// StaffReader đọc nhân viên. Mọi method chạy trong transaction của ctx.
type StaffReader interface {
	// List trả mọi nhân viên theo tên hiển thị tăng dần.
	List(ctx context.Context) ([]StaffView, error)
	// Get trả một nhân viên theo id; id của khách hoặc không tồn tại trả NotFound.
	Get(ctx context.Context, id uuid.UUID) (StaffView, error)
}

// Staff đọc nhân viên.
//
// shortcut: trả mọi nhân viên, phân trang khi vượt 500 người.
type Staff struct {
	tx     app.Transactor
	reader StaffReader
}

// NewStaff tạo Staff.
func NewStaff(tx app.Transactor, reader StaffReader) *Staff {
	return &Staff{tx: tx, reader: reader}
}

// normalizeAssignments đổi Farms/Warehouses nil thành rỗng để DTO luôn có slice không nil.
func normalizeAssignments(assignments []AssignmentView) []AssignmentView {
	if assignments == nil {
		return []AssignmentView{}
	}
	for i := range assignments {
		if assignments[i].Farms == nil {
			assignments[i].Farms = []string{}
		}
		if assignments[i].Warehouses == nil {
			assignments[i].Warehouses = []string{}
		}
	}
	return assignments
}

// normalizeStaffView đổi danh sách nil thành rỗng để DTO luôn có slice không nil.
func normalizeStaffView(v StaffView) StaffView {
	v.Assignments = normalizeAssignments(v.Assignments)
	return v
}

// List trả mọi nhân viên trong transaction.
func (s *Staff) List(ctx context.Context) ([]StaffView, error) {
	var items []StaffView
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		v, err := s.reader.List(ctx)
		items = v
		return err
	})
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []StaffView{}, nil
	}
	for i := range items {
		items[i] = normalizeStaffView(items[i])
	}
	return items, nil
}

// Get trả một nhân viên theo id trong transaction; id của khách trả NotFound từ reader.
func (s *Staff) Get(ctx context.Context, id uuid.UUID) (StaffView, error) {
	var view StaffView
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		v, err := s.reader.Get(ctx, id)
		view = v
		return err
	})
	if err != nil {
		return StaffView{}, err
	}
	return normalizeStaffView(view), nil
}
