package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgtype"

	"uuid"

	"minibox/services/identity/internal/app/query"
)

// StaffReader đọc nhân viên trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
//
// shortcut: trả mọi nhân viên, phân trang khi vượt 500 người.
type StaffReader struct{}

// NewStaffReader tạo StaffReader.
func NewStaffReader() *StaffReader { return &StaffReader{} }

// staffAssignmentJSON là phân công dạng JSON do SQL trả về.
type staffAssignmentJSON struct {
	RoleCode   string   `json:"role_code"`
	RoleName   string   `json:"role_name"`
	Farms      []string `json:"farms"`
	Warehouses []string `json:"warehouses"`
}

// staffViewFromRow đổi một dòng SQL thành StaffView, giải mã assignments_json.
func staffViewFromRow(id uuid.UUID, displayName, email, status string, mfaEnabled bool, lastSignIn pgtype.Timestamptz, version int32, assignmentsJSON []byte, lastActiveOwner bool) (query.StaffView, error) {
	var raw []staffAssignmentJSON
	if len(assignmentsJSON) > 0 {
		if err := json.Unmarshal(assignmentsJSON, &raw); err != nil {
			return query.StaffView{}, err
		}
	}
	assignments := make([]query.AssignmentView, 0, len(raw))
	for _, a := range raw {
		farms := a.Farms
		if farms == nil {
			farms = []string{}
		}
		warehouses := a.Warehouses
		if warehouses == nil {
			warehouses = []string{}
		}
		assignments = append(assignments, query.AssignmentView{
			RoleCode: a.RoleCode, RoleName: a.RoleName, Farms: farms, Warehouses: warehouses,
		})
	}
	return query.StaffView{
		ID: id, DisplayName: displayName, Email: email, Status: status,
		MFAEnabled: mfaEnabled, LastSignInAt: timePtr(lastSignIn), Version: int(version),
		LastActiveOwner: lastActiveOwner, Assignments: assignments,
	}, nil
}

// List trả mọi nhân viên theo tên hiển thị tăng dần trong đúng một truy vấn.
func (r *StaffReader) List(ctx context.Context) ([]query.StaffView, error) {
	rows, err := queries(ctx).ListStaff(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]query.StaffView, 0, len(rows))
	for _, row := range rows {
		v, err := staffViewFromRow(row.ID, row.DisplayName, row.Email, row.Status,
			row.MfaEnabled, row.LastSignInAt, row.Version, row.AssignmentsJson, row.LastActiveOwner)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Get trả một nhân viên theo id trong đúng một truy vấn; id của khách trả NotFound.
func (r *StaffReader) Get(ctx context.Context, id uuid.UUID) (query.StaffView, error) {
	row, err := queries(ctx).GetStaff(ctx, id)
	if err != nil {
		return query.StaffView{}, mapErr(err)
	}
	return staffViewFromRow(row.ID, row.DisplayName, row.Email, row.Status,
		row.MfaEnabled, row.LastSignInAt, row.Version, row.AssignmentsJson, row.LastActiveOwner)
}
