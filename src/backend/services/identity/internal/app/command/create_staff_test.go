package command_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/app"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
	"minibox/services/identity/internal/store"
)

var staffNow = time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)

// staffEnv bọc env của CreateOwner, thêm RoleRepo, use case CreateStaff và tài khoản
// người thực hiện thật trong DB để audit_log thỏa khóa ngoại actor_account_id.
type staffEnv struct {
	*env
	auditor      app.Auditor
	createStaff  *command.CreateStaff
	ownerID      uuid.UUID
	managerID    uuid.UUID
	spareOwnerID uuid.UUID
}

func newStaffEnv(t *testing.T) *staffEnv {
	t.Helper()
	e := setup(t)
	s := &staffEnv{env: e, auditor: audit.Writer{}}
	s.createStaff = command.NewCreateStaff(e.tx, e.accounts, store.NewRoleRepo(), e.assignments, s.auditor, e.clock)
	s.ownerID = s.addActor(t, "owner@minibox.vn", "Người Thực Hiện", domain.StatusActive, "dummy-hash", []domain.Assignment{{RoleCode: domain.OwnerRole}})
	// Người quản lý không phải chủ shop: vai trò warehouse có phạm vi trong DB, quyền chỉ ở context.
	s.managerID = s.addActor(t, "manager@minibox.vn", "Người Quản Lý", domain.StatusActive, "dummy-hash", []domain.Assignment{{RoleCode: "warehouse", Warehouses: []string{"kho-hn"}}})
	// Chủ shop dự bị: giữ đúng hai chủ shop active trong env để các test khóa/gỡ chủ shop
	// bằng ownerCtx không vướng last_owner, trong khi manager ở trên không phải chủ shop.
	s.spareOwnerID = s.addActor(t, "owner-phu@minibox.vn", "Chủ Shop Phụ", domain.StatusActive, "dummy-hash", []domain.Assignment{{RoleCode: domain.OwnerRole}})
	return s
}

// addActor thêm một tài khoản nhân viên active vào DB và trả id.
func (s *staffEnv) addActor(t *testing.T, email, display string, status domain.AccountStatus, hash string, assignments []domain.Assignment) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	acc := domain.RestoreAccount(id, domain.KindStaff, email, email, nil, display, hash, status, 1, staffNow, staffNow)
	if err := s.tx.Do(context.Background(), func(ctx context.Context) error {
		if err := s.accounts.Add(ctx, acc); err != nil {
			return err
		}
		if len(assignments) > 0 {
			return s.assignments.Replace(ctx, id, assignments, staffNow)
		}
		return nil
	}); err != nil {
		t.Fatalf("tạo actor %s: %v", email, err)
	}
	return id
}

// actorCtx trả context mang người thực hiện có các quyền toàn hệ thống cho trước,
// đã xác thực MFA, với id là tài khoản thật trong DB.
func (s *staffEnv) actorCtx(id uuid.UUID, permCodes ...string) context.Context {
	return currentuser.With(context.Background(), currentuser.User{
		ID:                    id,
		Kind:                  "staff",
		AuthenticatedAt:       staffNow,
		AuthenticationMethods: []string{"pwd", "mfa"},
		Permissions:           map[string][]string{"*": permCodes},
	})
}

func (s *staffEnv) ownerCtx() context.Context { return s.actorCtx(s.ownerID, domain.Permissions()...) }

// warehouseAssignments là phân công mẫu cho nhân viên thành công.
func warehouseAssignments() []domain.Assignment {
	return []domain.Assignment{{RoleCode: "warehouse", Warehouses: []string{"kho-hn", "kho-hcm"}}}
}

// countByEmailNorm đếm tài khoản theo email chuẩn hóa bằng kết nối riêng,
// ngoài transaction của use case.
func (s *staffEnv) countByEmailNorm(t *testing.T, norm string) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), "SELECT count(*) FROM account WHERE email_normalized = $1", norm).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// auditRow là một dòng audit_log đọc bằng kết nối riêng.
type auditRow struct {
	Action     string
	ActorID    *uuid.UUID
	ActorName  string
	TargetKind string
	TargetID   uuid.UUID
	TargetName string
	Before     []string
	After      []string
	TraceID    *string
}

func (s *staffEnv) auditRows(t *testing.T) []auditRow {
	t.Helper()
	rows, err := s.pool.Query(context.Background(),
		"SELECT action, actor_account_id, COALESCE(actor_name,''), target_kind, target_id, target_name, before_values, after_values, trace_id FROM audit_log ORDER BY created_at, id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.Action, &r.ActorID, &r.ActorName, &r.TargetKind, &r.TargetID, &r.TargetName, &r.Before, &r.After, &r.TraceID); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCreateStaffCreatesPendingStaffWithAssignmentsTokenAndAudit(t *testing.T) {
	s := newStaffEnv(t)
	ctx := s.ownerCtx()
	in := command.CreateStaffInput{
		DisplayName: "Nguyễn Văn An",
		Email:       " An@Minibox.VN ",
		Assignments: warehouseAssignments(),
	}
	out, err := s.createStaff.Handle(ctx, in)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if out.ID == (uuid.UUID{}) {
		t.Fatal("ID rỗng")
	}
	if out.ActivationToken == "" {
		t.Fatal("ActivationToken rỗng")
	}
	// Tài khoản pending, chưa có mật khẩu, đủ phân công.
	var acc *domain.Account
	err = s.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		acc, err = s.accounts.ByID(ctx, out.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Kind() != domain.KindStaff || acc.Status() != domain.StatusPending ||
		acc.DisplayName() != "Nguyễn Văn An" || acc.Email() != "An@Minibox.VN" ||
		acc.EmailNormalized() != "an@minibox.vn" || acc.PasswordHash() != "" {
		t.Fatalf("tài khoản = kind %s status %s display %q email %q norm %q hash %q",
			acc.Kind(), acc.Status(), acc.DisplayName(), acc.Email(), acc.EmailNormalized(), acc.PasswordHash())
	}
	var grants []domain.Grant
	err = s.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		grants, err = s.assignments.Grants(ctx, out.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].RoleCode != "warehouse" ||
		strings.Join(grants[0].Warehouses, ",") != "kho-hn,kho-hcm" || len(grants[0].Farms) != 0 {
		t.Fatalf("grants = %+v, muốn đúng warehouse kho-hn,kho-hcm", grants)
	}
	// Token kích hoạt được use case Activate.
	if err := s.activate.Handle(context.Background(), command.ActivateInput{Token: out.ActivationToken, Password: strongPassword}); err != nil {
		t.Fatalf("token kích hoạt phải dùng được: %v", err)
	}
	// Nhật ký staff_created với After là các Label; token không có trong nhật ký.
	rows := s.auditRows(t)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn đúng 1 staff_created: %+v", len(rows), rows)
	}
	r := rows[0]
	want := []string{"Nhân viên kho: kho-hn, kho-hcm"}
	if r.Action != app.ActionStaffCreated || r.TargetKind != "account" || r.TargetID != out.ID ||
		r.TargetName != "Nguyễn Văn An" || len(r.Before) != 0 || !slices.Equal(r.After, want) {
		t.Fatalf("audit row = %+v, muốn staff_created target %s after %v", r, out.ID, want)
	}
	if r.ActorID == nil || *r.ActorID != s.ownerID {
		t.Fatalf("ActorID = %v, muốn %s", r.ActorID, s.ownerID)
	}
	for _, v := range append(append([]string{}, r.Before...), r.After...) {
		if strings.Contains(v, out.ActivationToken) {
			t.Fatal("nhật ký chứa token kích hoạt")
		}
	}
	if r.TraceID != nil && *r.TraceID != "" && strings.Contains(*r.TraceID, out.ActivationToken) {
		t.Fatal("trace_id chứa token kích hoạt")
	}
}

func TestCreateStaffDuplicateEmailDifferentCaseIsTaken(t *testing.T) {
	s := newStaffEnv(t)
	ctx := s.ownerCtx()
	if _, err := s.createStaff.Handle(ctx, command.CreateStaffInput{
		DisplayName: "Người Một", Email: "trung@minibox.vn", Assignments: warehouseAssignments(),
	}); err != nil {
		t.Fatalf("tạo đầu tiên: %v", err)
	}
	_, err := s.createStaff.Handle(ctx, command.CreateStaffInput{
		DisplayName: "Người Hai", Email: "TRUNG@minibox.vn", Assignments: warehouseAssignments(),
	})
	wantCode(t, err, "email_taken")
	wantErr(t, err, apperr.Conflict, "email_taken")
	if n := s.countByEmailNorm(t, "trung@minibox.vn"); n != 1 {
		t.Fatalf("số tài khoản email chuẩn hóa trung = %d, muốn 1 (không tạo trùng)", n)
	}
	if rows := s.auditRows(t); len(rows) != 1 {
		t.Fatalf("audit rows = %d, muốn chỉ 1 staff_created đầu", len(rows))
	}
}

func TestCreateStaffDisplayNameInvalid(t *testing.T) {
	cases := []struct {
		name string
		disp string
	}{
		{"rỗng", ""},
		{"toàn khoảng trắng", "   "},
		{"quá 100 ký tự", strings.Repeat("a", 101)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStaffEnv(t)
			_, err := s.createStaff.Handle(s.ownerCtx(), command.CreateStaffInput{
				DisplayName: tc.disp, Email: "ten@minibox.vn", Assignments: warehouseAssignments(),
			})
			wantCode(t, err, "display_name_invalid")
			wantErr(t, err, apperr.Validation, "display_name_invalid")
			if n := s.countByEmailNorm(t, "ten@minibox.vn"); n != 0 {
				t.Fatalf("tài khoản được tạo dù tên không hợp lệ: %d", n)
			}
		})
	}
}

// Tên đúng 100 ký tự tiếng Việt nhiều byte phải tạo thành công: giới hạn đếm theo ký tự, không theo byte.
func TestCreateStaffDisplayName100RunesAccepted(t *testing.T) {
	s := newStaffEnv(t)
	name := strings.Repeat("Á", 100)
	if utf8.RuneCountInString(name) != 100 || len(name) <= 100 {
		t.Fatalf("tên mẫu = %d ký tự, %d byte; muốn 100 ký tự nhiều hơn 100 byte", utf8.RuneCountInString(name), len(name))
	}
	out, err := s.createStaff.Handle(s.ownerCtx(), command.CreateStaffInput{
		DisplayName: name, Email: "ten-dai@minibox.vn", Assignments: warehouseAssignments(),
	})
	if err != nil {
		t.Fatalf("Handle tên 100 ký tự tiếng Việt: %v", err)
	}
	var acc *domain.Account
	err = s.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		acc, err = s.accounts.ByID(ctx, out.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if acc.DisplayName() != name {
		t.Fatalf("DisplayName = %q, muốn %q", acc.DisplayName(), name)
	}
}

func TestCreateStaffNonOwnerAssigningOwnerGetsPrivilegeExceeded(t *testing.T) {
	s := newStaffEnv(t)
	// Người không phải chủ shop: có quyền tạo nhân viên nhưng thiếu quyền của owner.
	ctx := s.actorCtx(s.managerID, domain.PermStaffManage)
	_, err := s.createStaff.Handle(ctx, command.CreateStaffInput{
		DisplayName: "Chủ Mới", Email: "chu-moi@minibox.vn",
		Assignments: []domain.Assignment{{RoleCode: domain.OwnerRole}},
	})
	wantCode(t, err, "privilege_exceeded")
	if n := s.countByEmailNorm(t, "chu-moi@minibox.vn"); n != 0 {
		t.Fatalf("tài khoản được tạo dù giao owner vượt quyền: %d", n)
	}
	if rows := s.auditRows(t); len(rows) != 0 {
		t.Fatalf("audit rows = %d, muốn không tạo gì", len(rows))
	}
}
