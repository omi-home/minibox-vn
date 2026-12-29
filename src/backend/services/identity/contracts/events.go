// Package contracts chứa hợp đồng sự kiện của identity phát ra.
package contracts

import (
	"time"

	"uuid"
)

// AccountRegisteredV1 là tên của sự kiện tài khoản được đăng ký tại identity.
const AccountRegisteredV1 = "identity.AccountRegistered.v1"

// AccountRegistered là nội dung sự kiện khi một tài khoản mới được tạo.
type AccountRegistered struct {
	// AccountID là id của tài khoản vừa được tạo.
	AccountID uuid.UUID `json:"accountId"`
	// Kind là loại tài khoản: "customer" hoặc "staff".
	Kind string `json:"kind"`
	// RegisteredAt là thời điểm tài khoản được tạo.
	RegisteredAt time.Time `json:"registeredAt"`
}
