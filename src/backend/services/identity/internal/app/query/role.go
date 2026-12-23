package query

import (
	"context"

	"uuid"

	"minibox/services/identity/internal/app"
)

// RoleView là một vai trò đã chiếu ra DTO đọc.
type RoleView struct {
	// Code là mã vai trò.
	Code string
	// Name là tên hiển thị của vai trò.
	Name string
	// Description là mô tả công việc của vai trò.
	Description string
	// Limitation là giới hạn của vai trò.
	Limitation string
	// Permissions là tập mã quyền hiện tại, đã sắp theo danh mục.
	Permissions []string
	// HolderCount là số phân công đang giữ vai trò.
	HolderCount int
	// Version là số phiên bản để khóa lạc quan khi sửa quyền.
	Version int
	// Holders là người đang giữ vai trò kèm phạm vi; List để rỗng.
	Holders []HolderView
}

// HolderView là một người đang giữ vai trò kèm phạm vi đã giao.
type HolderView struct {
	// ID là khóa chính của tài khoản giữ vai trò.
	ID uuid.UUID
	// DisplayName là tên hiển thị của người giữ.
	DisplayName string
	// Farms là các mã trang trại giới hạn phạm vi; rỗng khi không giới hạn farm.
	Farms []string
	// Warehouses là các mã kho giới hạn phạm vi; rỗng khi không giới hạn kho.
	Warehouses []string
}

// RoleReader đọc vai trò đã chiếu ra DTO. Mọi method chạy trong transaction của ctx.
type RoleReader interface {
	// List trả mọi vai trò theo thứ tự position, Holders rỗng.
	List(ctx context.Context) ([]RoleView, error)
	// Get trả vai trò theo mã kèm người giữ; mã lạ trả NotFound.
	Get(ctx context.Context, code string) (RoleView, error)
}

// Roles đọc vai trò và người giữ vai trò.
type Roles struct {
	tx     app.Transactor
	reader RoleReader
}

// NewRoles tạo Roles.
func NewRoles(tx app.Transactor, reader RoleReader) *Roles {
	return &Roles{tx: tx, reader: reader}
}

// List trả mọi vai trò trong transaction; Holders mỗi vai trò luôn rỗng.
func (r *Roles) List(ctx context.Context) ([]RoleView, error) {
	var roles []RoleView
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		v, err := r.reader.List(ctx)
		roles = v
		return err
	})
	if err != nil {
		return nil, err
	}
	if roles == nil {
		roles = []RoleView{}
	}
	for i := range roles {
		roles[i] = normaliseRole(roles[i])
	}
	return roles, nil
}

// Get trả vai trò theo mã kèm người giữ trong transaction; mã lạ trả lỗi của reader.
func (r *Roles) Get(ctx context.Context, code string) (RoleView, error) {
	var role RoleView
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		v, err := r.reader.Get(ctx, code)
		role = v
		return err
	})
	if err != nil {
		return RoleView{}, err
	}
	return normaliseRole(role), nil
}

// normaliseRole đổi các danh sách nil thành rỗng để JSON luôn là mảng.
func normaliseRole(v RoleView) RoleView {
	if v.Permissions == nil {
		v.Permissions = []string{}
	}
	if v.Holders == nil {
		v.Holders = []HolderView{}
	}
	for i := range v.Holders {
		if v.Holders[i].Farms == nil {
			v.Holders[i].Farms = []string{}
		}
		if v.Holders[i].Warehouses == nil {
			v.Holders[i].Warehouses = []string{}
		}
	}
	return v
}
