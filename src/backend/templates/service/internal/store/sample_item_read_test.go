// Khi chép mẫu: thay dữ liệu và thứ tự mong đợi bằng phần đọc của service mới.

package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/uow"
	"minibox/templates/service/internal/app/query"
	"minibox/templates/service/internal/domain"
	"minibox/templates/service/internal/store"
)

// listItems đọc danh sách trong một transaction.
func listItems(t *testing.T, u *uow.UnitOfWork) []query.SampleItemView {
	t.Helper()
	var got []query.SampleItemView
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		var err error
		got, err = store.NewSampleItemReader().List(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestSampleItemReaderListOrder kiểm danh sách đúng nội dung, theo thứ tự
// tiếng Việt, hai dòng trùng tên thì theo id.
func TestSampleItemReaderListOrder(t *testing.T) {
	pool, u := setup(t)
	if got := listItems(t, u); got == nil || len(got) != 0 {
		t.Errorf("bảng trống: List = %#v, muốn danh sách rỗng không nil", got)
	}

	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	low, high := uuid.MustParse("01900000-0000-7000-8000-000000000001"), uuid.MustParse("01900000-0000-7000-8000-000000000002")
	anh, binh := uuid.NewV7(), uuid.NewV7()
	repo := store.NewSampleItemRepo(pool)
	if err := u.Do(context.Background(), func(ctx context.Context) error {
		for i, v := range []query.SampleItemView{{ID: high, Name: "Đức"}, {ID: binh, Name: "Bình"}, {ID: low, Name: "Đức"}, {ID: anh, Name: "Ánh"}} {
			created := at.Add(time.Duration(i) * time.Hour)
			if err := repo.Add(ctx, domain.RestoreSampleItem(v.ID, v.Name, 1, created, created)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []query.SampleItemView{
		{ID: anh, Name: "Ánh", CreatedAt: at.Add(3 * time.Hour)},
		{ID: binh, Name: "Bình", CreatedAt: at.Add(time.Hour)},
		{ID: low, Name: "Đức", CreatedAt: at.Add(2 * time.Hour)},
		{ID: high, Name: "Đức", CreatedAt: at},
	}
	if got := listItems(t, u); !reflect.DeepEqual(got, want) {
		t.Errorf("List = %+v\nmuốn %+v", got, want)
	}
}

// TestSampleItemReaderListError kiểm lỗi của database được trả ra, không thành danh sách rỗng.
func TestSampleItemReaderListError(t *testing.T) {
	_, u := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	var got []query.SampleItemView
	err := u.Do(ctx, func(ctx context.Context) error {
		cancel()
		var err error
		got, err = store.NewSampleItemReader().List(ctx)
		return err
	})
	if !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("List = %v, %v; muốn nil và context.Canceled", got, err)
	}
}
