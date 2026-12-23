package query

import (
	"context"
	"time"

	"uuid"

	"minibox/services/identity/internal/app"
)

// AuditPageSize là số dòng tối đa mỗi trang nhật ký.
const AuditPageSize = 20

// AuditFilter là bộ lọc danh sách nhật ký: ActorID lọc người thực hiện, SubjectID khớp
// người thực hiện hoặc đối tượng, Action lọc đúng mã, From tính cả mốc còn To không tính
// mốc, Page nhỏ hơn 1 coi như trang 1.
type AuditFilter struct {
	// ActorID là tài khoản thực hiện cần lọc; nil thì không lọc.
	ActorID *uuid.UUID
	// SubjectID là tài khoản cần lọc ở cả vai người thực hiện lẫn đối tượng; nil thì không lọc.
	SubjectID *uuid.UUID
	// Action là mã thao tác cần lọc; rỗng thì không lọc.
	Action string
	// From là mốc thời gian bắt đầu, tính cả mốc; nil thì không lọc.
	From *time.Time
	// To là mốc thời gian kết thúc, không tính mốc; nil thì không lọc.
	To *time.Time
	// Page là số trang bắt đầu từ 1; nhỏ hơn 1 coi như trang 1.
	Page int
}

// AuditView là một dòng nhật ký đã chiếu ra DTO đọc.
type AuditView struct {
	// ID là khóa chính của dòng nhật ký.
	ID uuid.UUID
	// At là thời điểm ghi nhật ký.
	At time.Time
	// ActorName là tên người thực hiện từ tài khoản, thiếu thì từ actor_name đã ghi; rỗng khi không có ai.
	ActorName string
	// Action là mã thao tác.
	Action string
	// TargetName là tên đối tượng bị tác động tại thời điểm ghi.
	TargetName string
	// Before là các giá trị trước khi đổi.
	Before []string
	// After là các giá trị sau khi đổi.
	After []string
}

// AuditPage là một trang nhật ký kèm tổng số dòng khớp bộ lọc.
type AuditPage struct {
	// Items là các dòng của trang hiện tại theo thứ tự mới nhất trước.
	Items []AuditView
	// Total là tổng số dòng khớp bộ lọc ở mọi trang.
	Total int
}

// AuditReader đọc nhật ký đã lọc và phân trang. Mọi method chạy trong transaction của ctx.
type AuditReader interface {
	// List trả một trang nhật ký theo bộ lọc, đã sắp mới nhất trước.
	List(ctx context.Context, f AuditFilter) (AuditPage, error)
}

// Audit đọc nhật ký theo bộ lọc và phân trang.
type Audit struct {
	tx     app.Transactor
	reader AuditReader
}

// NewAudit tạo Audit.
func NewAudit(tx app.Transactor, reader AuditReader) *Audit {
	return &Audit{tx: tx, reader: reader}
}

// List trả một trang nhật ký theo bộ lọc trong transaction; trang vượt cuối trả danh sách
// rỗng nhưng Total vẫn đúng.
func (a *Audit) List(ctx context.Context, f AuditFilter) (AuditPage, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	var page AuditPage
	err := a.tx.Do(ctx, func(ctx context.Context) error {
		p, err := a.reader.List(ctx, f)
		page = p
		return err
	})
	if err != nil {
		return AuditPage{}, err
	}
	if page.Items == nil {
		page.Items = []AuditView{}
	}
	return page, nil
}
