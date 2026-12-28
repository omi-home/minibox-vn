package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"uuid"

	"minibox/services/identity/internal/app/query"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"
)

// RoleReader đọc vai trò trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type RoleReader struct{}

// NewRoleReader tạo RoleReader.
func NewRoleReader() *RoleReader { return &RoleReader{} }

// holderRow là một dòng trong mảng jsonb holders của GetRoleForRead.
type holderRow struct {
	AccountID   uuid.UUID `json:"account_id"`
	DisplayName string    `json:"display_name"`
	Farms       []string  `json:"farms"`
	Warehouses  []string  `json:"warehouses"`
}

// orderPermissions sắp quyền theo danh mục domain.Permissions().
func orderPermissions(codes []string) []string {
	catalogue := domain.Permissions()
	out := append([]string(nil), codes...)
	slices.SortStableFunc(out, func(a, b string) int {
		ia, ib := slices.Index(catalogue, a), slices.Index(catalogue, b)
		switch {
		case ia < ib:
			return -1
		case ia > ib:
			return 1
		default:
			return 0
		}
	})
	return out
}

// List trả mọi vai trò theo position tăng dần, kèm tập quyền đã sắp và HolderCount;
// Holders luôn rỗng.
func (r *RoleReader) List(ctx context.Context) ([]query.RoleView, error) {
	rows, err := queries(ctx).ListRolesForRead(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]query.RoleView, 0, len(rows))
	for _, row := range rows {
		perms := row.Permissions
		if perms == nil {
			perms = []string{}
		}
		out = append(out, query.RoleView{
			Code:        row.Code,
			Name:        row.Name,
			Description: row.Description,
			Limitation:  row.Limitation,
			Permissions: orderPermissions(perms),
			HolderCount: int(row.HolderCount),
			Version:     int(row.Version),
			Holders:     []query.HolderView{},
		})
	}
	return out, nil
}

// decodeHolders giải mảng jsonb holders thành HolderView; nil thành danh sách rỗng.
// Farms và Warehouses nil thành rỗng, trình tự giữ nguyên như DB trả.
func decodeHolders(raw db.GetRoleForReadRow) ([]query.HolderView, error) {
	if raw.Holders == nil {
		return []query.HolderView{}, nil
	}
	data, err := json.Marshal(raw.Holders)
	if err != nil {
		return nil, fmt.Errorf("mã hoá holders: %w", err)
	}
	var rows []holderRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("giải mã holders: %w", err)
	}
	holders := make([]query.HolderView, 0, len(rows))
	for _, h := range rows {
		farms := h.Farms
		if farms == nil {
			farms = []string{}
		}
		warehouses := h.Warehouses
		if warehouses == nil {
			warehouses = []string{}
		}
		holders = append(holders, query.HolderView{
			ID: h.AccountID, DisplayName: h.DisplayName, Farms: farms, Warehouses: warehouses,
		})
	}
	return holders, nil
}

// Get trả vai trò theo mã kèm người giữ đã sắp theo tên hiển thị; mã lạ trả NotFound.
func (r *RoleReader) Get(ctx context.Context, code string) (query.RoleView, error) {
	row, err := queries(ctx).GetRoleForRead(ctx, code)
	if err != nil {
		return query.RoleView{}, mapErr(err)
	}
	holders, err := decodeHolders(row)
	if err != nil {
		return query.RoleView{}, err
	}
	perms := row.Permissions
	if perms == nil {
		perms = []string{}
	}
	return query.RoleView{
		Code:        row.Code,
		Name:        row.Name,
		Description: row.Description,
		Limitation:  row.Limitation,
		Permissions: orderPermissions(perms),
		HolderCount: int(row.HolderCount),
		Version:     int(row.Version),
		Holders:     holders,
	}, nil
}
