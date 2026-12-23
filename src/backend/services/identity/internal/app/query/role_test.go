package query_test

import (
	"context"
	"errors"
	"testing"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/services/identity/internal/app/query"
)

// fakeRoleReader là reader giả cho test tầng query.
type fakeRoleReader struct {
	list []query.RoleView
	get  query.RoleView
	err  error
}

// List trả danh sách và lỗi đã cấu hình.
func (r *fakeRoleReader) List(_ context.Context) ([]query.RoleView, error) {
	return r.list, r.err
}

// Get trả vai trò và lỗi đã cấu hình.
func (r *fakeRoleReader) Get(_ context.Context, _ string) (query.RoleView, error) {
	return r.get, r.err
}

// TestRolesListReturnsReaderError kiểm tra lỗi của reader được trả nguyên ở List.
func TestRolesListReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	_, err := query.NewRoles(directTx{}, &fakeRoleReader{err: want}).List(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, muốn lỗi reader nguyên vẹn %v", err, want)
	}
}

// TestRolesGetReturnsReaderError kiểm tra lỗi của reader được trả nguyên ở Get.
func TestRolesGetReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	_, err := query.NewRoles(directTx{}, &fakeRoleReader{err: want}).Get(context.Background(), "warehouse")
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, muốn lỗi reader nguyên vẹn %v", err, want)
	}
}

// TestRolesGetNotFound kiểm tra mã lạ trả NotFound nguyên vẹn từ reader.
func TestRolesGetNotFound(t *testing.T) {
	want := apperr.New(apperr.NotFound, "not_found", "Không tìm thấy dữ liệu.")
	_, err := query.NewRoles(directTx{}, &fakeRoleReader{err: want}).Get(context.Background(), "khong-co")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind != apperr.NotFound || ae.Code != "not_found" {
		t.Fatalf("err = %v, muốn NotFound not_found", err)
	}
}

// TestRolesListNilBecomesEmpty kiểm tra danh sách nil thành danh sách rỗng, không nil.
func TestRolesListNilBecomesEmpty(t *testing.T) {
	got, err := query.NewRoles(directTx{}, &fakeRoleReader{}).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("List = %v, muốn danh sách rỗng không nil", got)
	}
}

// TestRolesGetNormalisesNilSlices kiểm tra Get chuẩn hoá Permissions, Holders và
// Farms/Warehouses nil thành danh sách rỗng.
func TestRolesGetNormalisesNilSlices(t *testing.T) {
	holder := uuid.NewV7()
	reader := &fakeRoleReader{get: query.RoleView{
		Code:        "warehouse",
		HolderCount: 1,
		Holders:     []query.HolderView{{ID: holder, DisplayName: "Kho"}},
	}}
	got, err := query.NewRoles(directTx{}, reader).Get(context.Background(), "warehouse")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Permissions == nil {
		t.Errorf("Permissions = nil, muốn danh sách rỗng")
	}
	if len(got.Holders) != 1 {
		t.Fatalf("Holders = %v, muốn 1 người giữ", got.Holders)
	}
	if got.Holders[0].Farms == nil || got.Holders[0].Warehouses == nil {
		t.Errorf("Farms/Warehouses = %v/%v, muốn danh sách rỗng không nil",
			got.Holders[0].Farms, got.Holders[0].Warehouses)
	}
}

// TestRolesListNormalisesNilSlices kiểm tra List chuẩn hoá Permissions và Holders
// nil thành danh sách rỗng cho từng vai trò.
func TestRolesListNormalisesNilSlices(t *testing.T) {
	reader := &fakeRoleReader{list: []query.RoleView{{Code: "owner", HolderCount: 0}}}
	got, err := query.NewRoles(directTx{}, reader).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List có %d vai trò, muốn 1", len(got))
	}
	if got[0].Permissions == nil || got[0].Holders == nil {
		t.Errorf("Permissions/Holders = %v/%v, muốn danh sách rỗng không nil",
			got[0].Permissions, got[0].Holders)
	}
}

// TestRolesListPassThrough kiểm tra List trả nguyên dữ liệu reader khi không lỗi.
func TestRolesListPassThrough(t *testing.T) {
	want := []query.RoleView{{
		Code: "owner", HolderCount: 2, Version: 1,
		Permissions: []string{"identity.staff.read"},
		Holders:     []query.HolderView{},
	}}
	got, err := query.NewRoles(directTx{}, &fakeRoleReader{list: want}).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].Code != "owner" || got[0].HolderCount != 2 {
		t.Fatalf("got %+v, muốn %+v", got, want)
	}
	if len(got[0].Permissions) != 1 || got[0].Permissions[0] != "identity.staff.read" {
		t.Fatalf("Permissions = %v, muốn [identity.staff.read]", got[0].Permissions)
	}
}
