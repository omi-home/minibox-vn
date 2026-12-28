// Package domain chứa quy tắc thuần của miền service mẫu.
package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"uuid"

	"minibox/pkg/apperr"
)

// ErrSampleItemNameInvalid báo tên mặt hàng mẫu không hợp lệ: rỗng sau khi
// cắt khoảng trắng, hoặc dài hơn 100 ký tự.
var ErrSampleItemNameInvalid = apperr.New(apperr.Validation, "sample_item_name_invalid", "Tên mặt hàng mẫu không hợp lệ.")

// SampleItem là mặt hàng mẫu để mẫu có một đường đi ghi và đọc thật qua DB.
type SampleItem struct {
	id        uuid.UUID
	name      string
	version   int
	createdAt time.Time
	updatedAt time.Time
}

// NewSampleItem tạo mặt hàng mẫu mới. Tên được cắt khoảng trắng hai đầu;
// rỗng hoặc dài hơn 100 ký tự trả ErrSampleItemNameInvalid. Đếm ký tự theo
// rune nên tên có dấu tiếng Việt không bị tính thừa theo byte.
func NewSampleItem(id uuid.UUID, name string, now time.Time) (*SampleItem, error) {
	trimmed := strings.TrimSpace(name)
	if n := utf8.RuneCountInString(trimmed); n < 1 || n > 100 {
		return nil, ErrSampleItemNameInvalid
	}
	return &SampleItem{
		id: id, name: trimmed, version: 1, createdAt: now, updatedAt: now,
	}, nil
}

// RestoreSampleItem dựng lại mặt hàng mẫu từ DB, không kiểm tra quy tắc.
func RestoreSampleItem(id uuid.UUID, name string, version int, createdAt, updatedAt time.Time) *SampleItem {
	return &SampleItem{
		id: id, name: name, version: version, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// Saved đưa mặt hàng mẫu sang phiên bản version sau khi store lưu thành công,
// để cập nhật tiếp cùng đối tượng trong một transaction vẫn đúng khóa lạc quan.
func (i *SampleItem) Saved(version int) { i.version = version }

// ID trả khóa chính.
func (i *SampleItem) ID() uuid.UUID { return i.id }

// Name trả tên mặt hàng mẫu đã cắt khoảng trắng.
func (i *SampleItem) Name() string { return i.name }

// Version trả số phiên bản để khóa lạc quan.
func (i *SampleItem) Version() int { return i.version }

// CreatedAt trả thời điểm tạo.
func (i *SampleItem) CreatedAt() time.Time { return i.createdAt }

// UpdatedAt trả thời điểm sửa gần nhất.
func (i *SampleItem) UpdatedAt() time.Time { return i.updatedAt }
