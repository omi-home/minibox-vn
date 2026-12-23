package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"uuid"

	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store/db"
)

// AssignmentRepo lưu phân công vai trò kèm phạm vi trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type AssignmentRepo struct{}

// NewAssignmentRepo tạo AssignmentRepo.
func NewAssignmentRepo() *AssignmentRepo { return &AssignmentRepo{} }

// Grants trả phân công của tài khoản kèm tên và quyền của vai trò, theo thứ tự position của vai trò tăng dần.
// Một phân công không có dòng scope nghĩa là toàn hệ thống. Quyền được sắp theo danh mục domain.Permissions().
func (r *AssignmentRepo) Grants(ctx context.Context, accountID uuid.UUID) ([]domain.Grant, error) {
	rows, err := queries(ctx).ListGrants(ctx, accountID)
	if err != nil {
		return nil, mapErr(err)
	}
	grants := make([]domain.Grant, 0, len(rows))
	indexByID := make(map[uuid.UUID]int, len(rows))
	seenPerm := make(map[uuid.UUID]map[string]bool, len(rows))
	seenScope := make(map[uuid.UUID]map[string]bool, len(rows))
	for _, row := range rows {
		idx, ok := indexByID[row.AssignmentID]
		if !ok {
			idx = len(grants)
			indexByID[row.AssignmentID] = idx
			grants = append(grants, domain.Grant{
				Assignment:  domain.Assignment{RoleCode: row.RoleCode},
				RoleName:    row.RoleName,
				Permissions: []string{},
			})
			seenPerm[row.AssignmentID] = make(map[string]bool)
			seenScope[row.AssignmentID] = make(map[string]bool)
		}
		g := &grants[idx]
		if row.PermissionCode.Valid && row.PermissionCode.String != "" && !seenPerm[row.AssignmentID][row.PermissionCode.String] {
			seenPerm[row.AssignmentID][row.PermissionCode.String] = true
			g.Permissions = append(g.Permissions, row.PermissionCode.String)
		}
		if row.Kind.Valid && row.Kind.String != "" && row.ScopeCode.Valid && row.ScopeCode.String != "" {
			key := row.Kind.String + "\x00" + row.ScopeCode.String
			if !seenScope[row.AssignmentID][key] {
				seenScope[row.AssignmentID][key] = true
				switch row.Kind.String {
				case "farm":
					g.Farms = append(g.Farms, row.ScopeCode.String)
				case "warehouse":
					g.Warehouses = append(g.Warehouses, row.ScopeCode.String)
				}
			}
		}
	}
	for i := range grants {
		grants[i].Permissions = orderByCatalogue(grants[i].Permissions)
		if grants[i].Farms == nil {
			grants[i].Farms = []string{}
		}
		if grants[i].Warehouses == nil {
			grants[i].Warehouses = []string{}
		}
	}
	if grants == nil {
		grants = []domain.Grant{}
	}
	return grants, nil
}

// Replace thay toàn bộ phân công của tài khoản bằng assignments lúc now trong transaction của ctx:
// xóa trước rồi chèn từng phân công kèm phạm vi. Mã vai trò không có trong role trả
// domain.ErrAssignmentInvalid; transaction ngoài rollback nên phân công cũ còn nguyên.
func (r *AssignmentRepo) Replace(ctx context.Context, accountID uuid.UUID, assignments []domain.Assignment, now time.Time) error {
	q := queries(ctx)
	if err := q.DeleteRoleAssignments(ctx, accountID); err != nil {
		return mapErr(err)
	}
	for _, a := range assignments {
		roleID, err := q.GetRoleIDByCode(ctx, a.RoleCode)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAssignmentInvalid
		}
		if err != nil {
			return mapErr(err)
		}
		assignmentID := newID()
		if err := q.InsertRoleAssignment(ctx, db.InsertRoleAssignmentParams{
			ID: assignmentID, AccountID: accountID, RoleID: roleID, CreatedAt: ts(now),
		}); err != nil {
			return mapErr(err)
		}
		for _, code := range a.Farms {
			if err := q.InsertRoleAssignmentScope(ctx, db.InsertRoleAssignmentScopeParams{
				ID: newID(), RoleAssignmentID: assignmentID, Kind: "farm", Code: code, CreatedAt: ts(now),
			}); err != nil {
				return mapErr(err)
			}
		}
		for _, code := range a.Warehouses {
			if err := q.InsertRoleAssignmentScope(ctx, db.InsertRoleAssignmentScopeParams{
				ID: newID(), RoleAssignmentID: assignmentID, Kind: "warehouse", Code: code, CreatedAt: ts(now),
			}); err != nil {
				return mapErr(err)
			}
		}
	}
	return nil
}

// orderByCatalogue sắp mã quyền theo danh mục domain.Permissions() qua RestoreRole (mã ngoài danh mục xếp cuối, giữ thứ tự tương đối).
func orderByCatalogue(codes []string) []string {
	rank := make(map[string]int, len(domain.Permissions()))
	for i, code := range domain.Permissions() {
		rank[code] = i
	}
	out := append([]string(nil), codes...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rankOf(rank, out[j]) < rankOf(rank, out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func rankOf(rank map[string]int, code string) int {
	if v, ok := rank[code]; ok {
		return v
	}
	return len(rank) + 1
}

// ActiveOwners đếm chủ shop đang hoạt động: tài khoản staff trạng thái active có phân công owner toàn hệ thống.
func (r *AssignmentRepo) ActiveOwners(ctx context.Context) (int, error) {
	n, err := queries(ctx).CountActiveOwners(ctx)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(n), nil
}
