package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/apperr"
	"minibox/templates/service/internal/domain"
)

var t0 = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

// TestNewSampleItemCatKhoangTrang kiểm tên được cắt khoảng trắng hai đầu
// còn giữ nguyên dấu tiếng Việt bên trong.
func TestNewSampleItemCatKhoangTrang(t *testing.T) {
	id := uuid.NewV7()
	item, err := domain.NewSampleItem(id, "  Hộp Ánh  ", t0)
	if err != nil {
		t.Fatal(err)
	}
	if item.Name() != "Hộp Ánh" {
		t.Errorf("Name() = %q, muốn %q", item.Name(), "Hộp Ánh")
	}
	if item.ID() != id {
		t.Errorf("ID() = %v, muốn %v", item.ID(), id)
	}
	if item.Version() != 1 {
		t.Errorf("Version() = %d, muốn 1", item.Version())
	}
	if !item.CreatedAt().Equal(t0) || !item.UpdatedAt().Equal(t0) {
		t.Errorf("CreatedAt/UpdatedAt = %v/%v, muốn %v", item.CreatedAt(), item.UpdatedAt(), t0)
	}
}

// TestNewSampleItemTenKhongHopLe kiểm tên rỗng, toàn khoảng trắng và tên
// 101 ký tự đều bị từ chối với mã sample_item_name_invalid, không tạo được
// đối tượng nào.
func TestNewSampleItemTenKhongHopLe(t *testing.T) {
	for _, name := range []string{"", "   ", strings.Repeat("Á", 101)} {
		item, err := domain.NewSampleItem(uuid.NewV7(), name, t0)
		if err == nil {
			t.Fatalf("%q phải bị từ chối", name)
		}
		if item != nil {
			t.Errorf("%q: tạo được đối tượng %v dù có lỗi", name, item)
		}
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "sample_item_name_invalid" || ae.Kind != apperr.Validation {
			t.Errorf("%q: err = %v, muốn sample_item_name_invalid (%d)", name, err, apperr.Validation)
		}
	}
}

// TestNewSampleItemBienTrenDuoi kiểm đúng 100 ký tự có dấu và một ký tự
// đơn đều đạt; đếm theo ký tự chứ không theo byte.
func TestNewSampleItemBienTrenDuoi(t *testing.T) {
	hundred := strings.Repeat("Á", 100)
	item, err := domain.NewSampleItem(uuid.NewV7(), hundred, t0)
	if err != nil {
		t.Fatalf("100 ký tự Á phải đạt: %v", err)
	}
	if item.Name() != hundred {
		t.Errorf("tên 100 ký tự bị đổi: %q", item.Name())
	}
	one, err := domain.NewSampleItem(uuid.NewV7(), "Đ", t0)
	if err != nil {
		t.Fatalf("một ký tự phải đạt: %v", err)
	}
	if one.Name() != "Đ" {
		t.Errorf("Name() = %q, muốn %q", one.Name(), "Đ")
	}
	padded := " " + strings.Repeat("Đức", 33) + "1234 " // 33*3+4 = 103 ký tự sau khi cắt
	if _, err := domain.NewSampleItem(uuid.NewV7(), padded, t0); err == nil {
		t.Fatal("103 ký tự sau khi cắt khoảng trắng phải bị từ chối")
	}
}
