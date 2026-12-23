package store

import (
	"context"
	"errors"
	"slices"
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
	catalogue := domain.Permissions()
	for _, row := range rows {
		perms := row.Permissions
		slices.SortStableFunc(perms, func(a, b string) int {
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
		grants = append(grants, domain.Grant{
			Assignment: domain.Assignment{
				RoleCode:   row.RoleCode,
				Farms:      row.Farms,
				Warehouses: row.Warehouses,
			},
			RoleName:    row.RoleName,
			Permissions: perms,
		})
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

// ActiveOwners đếm chủ shop đang hoạt động: tài khoản staff trạng thái active có phân công owner toàn hệ thống.
// Phải gọi AccountRepository.LockOwnerCreation trước đó trong cùng transaction, nếu không hai transaction
// cùng gỡ owner của nhau có thể cùng đọc số cũ và để lại 0 chủ shop.
func (r *AssignmentRepo) ActiveOwners(ctx context.Context) (int, error) {
	n, err := queries(ctx).CountActiveOwners(ctx)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(n), nil
}
