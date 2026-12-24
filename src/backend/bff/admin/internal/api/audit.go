package api

import (
	"context"
	"encoding/json"
	"net/http"

	"minibox/bff/admin/internal/api/gen"
	"minibox/bff/admin/internal/clients/identity"
)

// auditEntryResponse đổi một AuditEntry của identity thành gen.AuditEntry
// để trả về trình duyệt; tên người thực hiện vắng mặt vẫn vắng mặt.
func auditEntryResponse(v identity.AuditEntry) gen.AuditEntry {
	return gen.AuditEntry{
		Id:         v.Id,
		At:         v.At,
		ActorName:  v.ActorName,
		Action:     v.Action,
		TargetName: v.TargetName,
		Before:     v.Before,
		After:      v.After,
	}
}

// auditListResponse đổi AuditList của identity thành gen.AuditList để trả
// về trình duyệt, giữ nguyên total và pageSize.
func auditListResponse(v identity.AuditList) gen.AuditList {
	items := make([]gen.AuditEntry, 0, len(v.Items))
	for _, item := range v.Items {
		items = append(items, auditEntryResponse(item))
	}
	return gen.AuditList{Items: items, Total: v.Total, PageSize: v.PageSize}
}

// ListAudit chuyển một trang nhật ký của identity về trình duyệt: bearer
// mang access token của phiên đã qua authorized; mọi tham số lọc trình
// duyệt gửi (page, actorId, subjectId, action, from, to) được chuyển
// nguyên tới identity; tham số sai bị bộ kiểm hợp đồng chặn 400 trước
// handler; 403 được giữ nguyên mã bởi forward; response không chứa token.
func (s *server) ListAudit(w http.ResponseWriter, r *http.Request, params gen.ListAuditParams) {
	req := &identity.ListAuditParams{
		Page:      params.Page,
		ActorId:   params.ActorId,
		SubjectId: params.SubjectId,
		Action:    params.Action,
		From:      params.From,
		To:        params.To,
	}
	s.forward(w, r, func(ctx context.Context, bearer identity.RequestEditorFn) (*http.Response, error) {
		return s.deps.Identity.ListAudit(ctx, req, bearer)
	}, func(resp *http.Response) error {
		var out identity.AuditList
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return json.NewEncoder(w).Encode(auditListResponse(out))
	})
}
