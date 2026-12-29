// Khi chép mẫu: thay SampleItemView bằng DTO đọc của service mới.

package query_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"uuid"

	"minibox/templates/service/internal/app/query"
)

// inTx đánh dấu ctx đang ở trong transaction của recordingTx.
type inTx struct{}

// recordingTx chạy fn với ctx đã đánh dấu.
type recordingTx struct{}

func (recordingTx) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(context.WithValue(ctx, inTx{}, true))
}

// fakeReader trả danh sách và lỗi đã cấu hình, từ chối khi gọi ngoài transaction.
type fakeReader struct {
	items []query.SampleItemView
	err   error
}

func (r fakeReader) List(ctx context.Context) ([]query.SampleItemView, error) {
	if ctx.Value(inTx{}) == nil {
		return nil, errors.New("đọc ngoài transaction")
	}
	return r.items, r.err
}

// TestListSampleItemsKeepsReaderOrder kiểm danh sách giữ nguyên nội dung và
// thứ tự của reader, đọc trong transaction.
func TestListSampleItemsKeepsReaderOrder(t *testing.T) {
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	want := []query.SampleItemView{
		{ID: uuid.NewV7(), Name: "Ánh", CreatedAt: at},
		{ID: uuid.NewV7(), Name: "Đức", CreatedAt: at.Add(-time.Hour)},
	}
	got, err := query.NewListSampleItems(recordingTx{}, fakeReader{items: want}).Handle(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Handle = %+v, muốn %+v", got, want)
	}
}

// TestListSampleItemsReturnsReaderError kiểm lỗi của reader được trả nguyên, không kèm danh sách.
func TestListSampleItemsReturnsReaderError(t *testing.T) {
	want := errors.New("lỗi reader")
	reader := fakeReader{items: []query.SampleItemView{{Name: "Ánh"}}, err: want}
	got, err := query.NewListSampleItems(recordingTx{}, reader).Handle(context.Background())
	if !errors.Is(err, want) || got != nil {
		t.Fatalf("Handle = %v, %v; muốn nil và lỗi reader", got, err)
	}
}
