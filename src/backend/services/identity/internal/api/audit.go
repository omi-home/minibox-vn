package api

import (
	"context"

	"github.com/oapi-codegen/runtime/types"

	"uuid"

	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/query"
)

// auditEntryResponse đổi một AuditView thành gen.AuditEntry; tên người thực
// hiện rỗng thì trường vắng mặt trong JSON.
func auditEntryResponse(v query.AuditView) gen.AuditEntry {
	entry := gen.AuditEntry{
		Id:         types.UUID(v.ID),
		At:         v.At,
		Action:     v.Action,
		TargetName: v.TargetName,
		Before:     v.Before,
		After:      v.After,
	}
	if v.ActorName != "" {
		name := v.ActorName
		entry.ActorName = &name
	}
	return entry
}

// ListAudit trả một trang nhật ký theo bộ lọc truy vấn, mới nhất trước; trang
// vượt cuối trả danh sách rỗng nhưng total vẫn đúng. Route khai quyền
// identity.audit.read ở phạm vi toàn hệ thống trong routes. Tham số sai bị
// bộ kiểm hợp đồng chặn 400 invalid_request trước handler.
func (s *server) ListAudit(ctx context.Context, req gen.ListAuditRequestObject) (gen.ListAuditResponseObject, error) {
	filter := query.AuditFilter{Page: 1}
	if req.Params.Page != nil {
		filter.Page = *req.Params.Page
	}
	if req.Params.ActorId != nil {
		id := uuid.UUID(*req.Params.ActorId)
		filter.ActorID = &id
	}
	if req.Params.SubjectId != nil {
		id := uuid.UUID(*req.Params.SubjectId)
		filter.SubjectID = &id
	}
	if req.Params.Action != nil {
		filter.Action = *req.Params.Action
	}
	if req.Params.From != nil {
		filter.From = req.Params.From
	}
	if req.Params.To != nil {
		filter.To = req.Params.To
	}
	page, err := s.deps.Audit.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	items := make([]gen.AuditEntry, 0, len(page.Items))
	for _, v := range page.Items {
		items = append(items, auditEntryResponse(v))
	}
	return gen.ListAudit200JSONResponse{
		Items:    items,
		Total:    page.Total,
		PageSize: query.AuditPageSize,
	}, nil
}
