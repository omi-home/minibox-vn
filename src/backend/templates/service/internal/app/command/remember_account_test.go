// Khi chép mẫu: thay dữ liệu sự kiện và nhật ký mong đợi bằng của consumer mới.

package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"uuid"

	"minibox/pkg/audit"
	"minibox/templates/service/internal/app"
	"minibox/templates/service/internal/app/command"
)

// fakeKnownAccounts ghi lại lần Save để kiểm use case chuyển đúng dữ liệu.
type fakeKnownAccounts struct {
	gotID   uuid.UUID
	gotKind string
	gotAt   time.Time
	err     error
}

// Save ghi lại tham số hoặc trả lỗi đã cấu hình.
func (f *fakeKnownAccounts) Save(_ context.Context, id uuid.UUID, kind string, registeredAt time.Time) error {
	f.gotID, f.gotKind, f.gotAt = id, kind, registeredAt
	return f.err
}

// fakeAuditor ghi lại entry nhận được hoặc trả lỗi đã cấu hình.
type fakeAuditor struct {
	got audit.Entry
	err error
}

// Write ghi lại entry hoặc trả lỗi đã cấu hình.
func (f *fakeAuditor) Write(_ context.Context, e audit.Entry) error {
	f.got = e
	return f.err
}

// TestRememberAccountLuuVaGhiNhatKy kiểm Handle lưu đúng tài khoản và ghi nhật ký không có người thực hiện.
func TestRememberAccountLuuVaGhiNhatKy(t *testing.T) {
	id := uuid.NewV7()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	repo := &fakeKnownAccounts{}
	aud := &fakeAuditor{}
	h := command.NewRememberAccount(repo, aud)
	if err := h.Handle(context.Background(), id, "staff", at); err != nil {
		t.Fatal(err)
	}
	if repo.gotID != id || repo.gotKind != "staff" || !repo.gotAt.Equal(at) {
		t.Errorf("Save = %s %q %v, muốn %s staff %v", repo.gotID, repo.gotKind, repo.gotAt, id, at)
	}
	if aud.got.Action != app.ActionKnownAccountRemembered || aud.got.Actor != nil ||
		aud.got.Target.Kind != "known_account" || aud.got.Target.ID != id {
		t.Errorf("nhật ký = %+v, muốn %s với target known_account %s không có người thực hiện",
			aud.got, app.ActionKnownAccountRemembered, id)
	}
}

// TestRememberAccountTuChoiIDrong kiểm id rỗng bị từ chối và không lưu, không ghi nhật ký.
func TestRememberAccountTuChoiIDrong(t *testing.T) {
	repo := &fakeKnownAccounts{}
	aud := &fakeAuditor{}
	h := command.NewRememberAccount(repo, aud)
	err := h.Handle(context.Background(), uuid.UUID{}, "staff", time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	if !errors.Is(err, command.ErrMalformed) {
		t.Errorf("Handle id rỗng = %v, muốn ErrMalformed", err)
	}
	if repo.gotID != (uuid.UUID{}) || repo.gotKind != "" {
		t.Errorf("Save đã chạy với %s %q, muốn không chạy", repo.gotID, repo.gotKind)
	}
	if aud.got.Action != "" {
		t.Errorf("nhật ký đã ghi %+v, muốn không ghi", aud.got)
	}
}

// TestRememberAccountBaoLoi kiểm lỗi của repo và nhật ký được trả nguyên.
func TestRememberAccountBaoLoi(t *testing.T) {
	boom := errors.New("boom")
	id := uuid.NewV7()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	h := command.NewRememberAccount(&fakeKnownAccounts{err: boom}, &fakeAuditor{})
	if err := h.Handle(context.Background(), id, "staff", at); !errors.Is(err, boom) {
		t.Errorf("lỗi lưu = %v, muốn boom", err)
	}
	h = command.NewRememberAccount(&fakeKnownAccounts{}, &fakeAuditor{err: boom})
	if err := h.Handle(context.Background(), id, "staff", at); !errors.Is(err, boom) {
		t.Errorf("lỗi nhật ký = %v, muốn boom", err)
	}
}
