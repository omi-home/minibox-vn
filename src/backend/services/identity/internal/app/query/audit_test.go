package query_test

import (
	"context"
	"errors"
	"testing"

	"minibox/services/identity/internal/app/query"
)

// fakeAuditReader là reader giả cho test tầng query; ghi lại bộ lọc nhận được.
type fakeAuditReader struct {
	page query.AuditPage
	err  error
	got  query.AuditFilter
}

// List trả trang và lỗi đã cấu hình, đồng thời lưu bộ lọc.
func (r *fakeAuditReader) List(_ context.Context, f query.AuditFilter) (query.AuditPage, error) {
	r.got = f
	return r.page, r.err
}

// TestAuditListNormalizesPageZero kiểm tra Page 0 được chuẩn hoá thành 1 trước khi gọi reader.
func TestAuditListNormalizesPageZero(t *testing.T) {
	reader := &fakeAuditReader{page: query.AuditPage{Total: 1}}
	got, err := query.NewAudit(directTx{}, reader).List(context.Background(), query.AuditFilter{Page: 0})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if reader.got.Page != 1 {
		t.Fatalf("reader nhận Page = %d, muốn 1", reader.got.Page)
	}
	if got.Total != 1 {
		t.Fatalf("Total = %d, muốn 1 (trang %+v)", got.Total, got)
	}
}

// TestAuditListReturnsReaderError kiểm tra lỗi của reader được trả nguyên.
func TestAuditListReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	_, err := query.NewAudit(directTx{}, &fakeAuditReader{err: want}).List(context.Background(), query.AuditFilter{Page: 1})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, muốn lỗi reader nguyên vẹn %v", err, want)
	}
}

// TestAuditListNilItemsBecomeEmpty kiểm tra Items nil thành danh sách rỗng, không phải nil.
func TestAuditListNilItemsBecomeEmpty(t *testing.T) {
	got, err := query.NewAudit(directTx{}, &fakeAuditReader{page: query.AuditPage{Total: 0}}).
		List(context.Background(), query.AuditFilter{Page: 1})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("Items = %v, muốn danh sách rỗng không nil", got.Items)
	}
}
