package query_test

import (
	"context"
	"errors"
	"testing"

	"uuid"

	"minibox/services/identity/internal/app/query"
)

// fakeStaffReader là reader giả cho test tầng query.
type fakeStaffReader struct {
	list []query.StaffView
	get  query.StaffView
	err  error
}

// List trả danh sách và lỗi đã cấu hình.
func (r *fakeStaffReader) List(_ context.Context) ([]query.StaffView, error) {
	return r.list, r.err
}

// Get trả nhân viên và lỗi đã cấu hình.
func (r *fakeStaffReader) Get(_ context.Context, _ uuid.UUID) (query.StaffView, error) {
	return r.get, r.err
}

// TestStaffListReturnsReaderError kiểm tra lỗi của reader được trả nguyên.
func TestStaffListReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	_, err := query.NewStaff(directTx{}, &fakeStaffReader{err: want}).List(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, muốn lỗi reader nguyên vẹn %v", err, want)
	}
}

// TestStaffGetReturnsReaderError kiểm tra lỗi của reader được trả nguyên.
func TestStaffGetReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	_, err := query.NewStaff(directTx{}, &fakeStaffReader{err: want}).Get(context.Background(), uuid.NewV7())
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, muốn lỗi reader nguyên vẹn %v", err, want)
	}
}

// TestStaffListNilBecomeEmpty kiểm tra danh sách nil thành rỗng, vàAssignments nil thành rỗng.
// Farms/Warehouses nil của từng phân công cũng thành rỗng.
func TestStaffListNilBecomeEmpty(t *testing.T) {
	got, err := query.NewStaff(directTx{}, &fakeStaffReader{}).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("List = %v, muốn danh sách rỗng không nil", got)
	}

	id := uuid.NewV7()
	one := &fakeStaffReader{list: []query.StaffView{
		{ID: id, Assignments: nil},
		{ID: uuid.NewV7(), Assignments: []query.AssignmentView{{RoleCode: "warehouse"}}},
	}}
	got, err = query.NewStaff(directTx{}, one).List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List = %+v, muốn 2 phần tử", got)
	}
	if got[0].Assignments == nil || len(got[0].Assignments) != 0 {
		t.Fatalf("Assignments[0] = %v, muốn rỗng không nil", got[0].Assignments)
	}
	a := got[1].Assignments[0]
	if a.Farms == nil || len(a.Farms) != 0 {
		t.Fatalf("Farms = %v, muốn rỗng không nil", a.Farms)
	}
	if a.Warehouses == nil || len(a.Warehouses) != 0 {
		t.Fatalf("Warehouses = %v, muốn rỗng không nil", a.Warehouses)
	}
}

// TestStaffGetNilAssignmentsBecomeEmpty kiểm tra Get chuẩn hoá danh sách phân công nil.
func TestStaffGetNilAssignmentsBecomeEmpty(t *testing.T) {
	r := &fakeStaffReader{get: query.StaffView{ID: uuid.NewV7()}}
	got, err := query.NewStaff(directTx{}, r).Get(context.Background(), uuid.NewV7())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Assignments == nil || len(got.Assignments) != 0 {
		t.Fatalf("Assignments = %v, muốn rỗng không nil", got.Assignments)
	}
}
