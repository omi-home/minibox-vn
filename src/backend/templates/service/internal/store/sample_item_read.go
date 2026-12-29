// Khi chép mẫu: thay truy vấn và SampleItemView bằng phần đọc của service mới.

package store

import (
	"context"

	"minibox/templates/service/internal/app/query"
)

// SampleItemReader đọc mặt hàng mẫu trong PostgreSQL; mọi method chạy trong transaction của uow.Do.
type SampleItemReader struct{}

// NewSampleItemReader tạo SampleItemReader.
func NewSampleItemReader() *SampleItemReader { return &SampleItemReader{} }

// List trả mọi mặt hàng mẫu theo tên theo thứ tự tiếng Việt, trùng tên thì theo id.
func (*SampleItemReader) List(ctx context.Context) ([]query.SampleItemView, error) {
	rows, err := queries(ctx).ListSampleItemsForRead(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]query.SampleItemView, 0, len(rows))
	for _, r := range rows {
		out = append(out, query.SampleItemView{ID: r.ID, Name: r.Name, CreatedAt: utc(r.CreatedAt)})
	}
	return out, nil
}
