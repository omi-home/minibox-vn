// Package contracts chứa hợp đồng sự kiện của service mẫu phát ra.
package contracts

import (
	"time"

	"uuid"
)

// SampleItemCreatedV1 là tên của sự kiện mặt hàng mẫu được tạo.
const SampleItemCreatedV1 = "sample.SampleItemCreated.v1"

// SampleItemCreated là nội dung sự kiện khi một mặt hàng mẫu được tạo.
type SampleItemCreated struct {
	// ItemID là id của mặt hàng mẫu vừa được tạo.
	ItemID uuid.UUID `json:"itemId"`
	// CreatedAt là thời điểm mặt hàng mẫu được tạo.
	CreatedAt time.Time `json:"createdAt"`
}
