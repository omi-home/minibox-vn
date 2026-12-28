package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"minibox/pkg/apperr"
	"minibox/services/identity/contracts"
	"minibox/services/identity/internal/app/command"
	"minibox/services/identity/internal/domain"
)

const strongPassword = "ngựa-vằn-ăn-cỏ-2026"

func TestCreateOwnerCreatesPendingStaff(t *testing.T) {
	e := setup(t)
	e.createOwner(t, " Chu@Minibox.VN ")
	var a *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind() != domain.KindStaff {
		t.Fatalf("Kind = %s, muốn staff", a.Kind())
	}
	if a.Status() != domain.StatusPending {
		t.Fatalf("Status = %s, muốn pending", a.Status())
	}
	if a.DisplayName() != "Chủ shop" {
		t.Fatalf("DisplayName = %q, muốn Chủ shop", a.DisplayName())
	}
	if a.Email() != "Chu@Minibox.VN" {
		t.Fatalf("Email = %q, muốn Chu@Minibox.VN", a.Email())
	}
	if a.EmailNormalized() != "chu@minibox.vn" {
		t.Fatalf("EmailNormalized = %q, muốn chu@minibox.vn", a.EmailNormalized())
	}
	if a.PasswordHash() != "" {
		t.Fatalf("PasswordHash = %q, muốn rỗng khi chưa kích hoạt", a.PasswordHash())
	}
	e.wantOwnerGrant(t, "chu@minibox.vn")
}

func TestCreateOwnerRejectsInvalidEmail(t *testing.T) {
	e := setup(t)
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khong-co-a-cong", DisplayName: "X"})
	wantCode(t, err, "email_invalid")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Validation {
		t.Fatalf("email_invalid phải là Validation, nhận %v", err)
	}
	if n := e.countStaff(t); n != 0 {
		t.Fatalf("staff = %d, muốn 0", n)
	}
}

func TestCreateOwnerRerunSameEmailReplacesLink(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	oldToken := e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(time.Minute)
	newToken := e.createOwner(t, "CHU@minibox.vn")
	if newToken == oldToken {
		t.Fatal("chạy lại phải cấp link mới")
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
	// Chạy lại khi còn pending không tạo phân công trùng: vẫn đúng một owner.
	e.wantOwnerGrant(t, "chu@minibox.vn")
	err := e.activate.Handle(ctx, command.ActivateInput{Token: oldToken, Password: strongPassword})
	wantCode(t, err, "activation_link_invalid")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: newToken, Password: strongPassword}); err != nil {
		t.Fatalf("link mới phải dùng được: %v", err)
	}
}

func TestCreateOwnerOtherEmailIsRejected(t *testing.T) {
	e := setup(t)
	e.createOwner(t, "chu@minibox.vn")
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khac@minibox.vn", DisplayName: "Khác"})
	wantCode(t, err, "owner_exists")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("owner_exists phải là Conflict, nhận %v", err)
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
	var a *domain.Account
	if err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if a.Email() != "chu@minibox.vn" || a.Status() != domain.StatusPending {
		t.Fatalf("chủ shop đầu = email %q status %s, muốn giữ nguyên khi từ chối email khác", a.Email(), a.Status())
	}
}

func TestCreateOwnerAfterActivationIsRejected(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := e.createOwner(t, "chu@minibox.vn")
	if err := e.activate.Handle(ctx, command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	_, err := e.create.Handle(ctx, command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
	wantCode(t, err, "owner_exists")
	if _, kind, ok := apperrOf(err); !ok || kind != apperr.Conflict {
		t.Fatalf("owner_exists sau kích hoạt phải là Conflict, nhận %v", err)
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1 (không tạo trùng sau kích hoạt)", n)
	}
	var a *domain.Account
	if err := e.tx.Do(ctx, func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if a.Status() != domain.StatusActive {
		t.Fatalf("Status = %s, muốn vẫn active sau khi từ chối tạo trùng", a.Status())
	}
	if a.PasswordHash() == "" {
		t.Fatal("PasswordHash rỗng sau kích hoạt, muốn giữ mật khẩu đã đặt")
	}
}

// TestCreateOwnerPublishesAccountRegistered kiểm tạo chủ shop mới phát đúng
// một dòng outbox identity.AccountRegistered.v1 với accountId của chủ shop,
// kind staff, registeredAt bằng giờ của clock, body không chứa email/tên/token.
func TestCreateOwnerPublishesAccountRegistered(t *testing.T) {
	e := setup(t)
	token := e.createOwner(t, "chu@minibox.vn")
	rows := staffOutboxRows(t, e)
	if len(rows) != 1 {
		t.Fatalf("outbox = %d dòng, muốn đúng 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.event != contracts.AccountRegisteredV1 {
		t.Errorf("event_name = %q, muốn %q", r.event, contracts.AccountRegisteredV1)
	}
	if !r.sentNull {
		t.Errorf("sent_at phải null khi relay chưa gửi")
	}
	var raw map[string]any
	if err := json.Unmarshal(r.body, &raw); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
	// registeredAt là giờ của fakeClock lúc tạo (năm 2026-12-22 theo setup).
	want := map[string]any{
		"accountId":    raw["accountId"],
		"kind":         "staff",
		"registeredAt": time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
	}
	if !reflect.DeepEqual(raw, want) {
		t.Errorf("body = %s, muốn đúng %v (accountId tự động)", r.body, want)
	}
	var evt contracts.AccountRegistered
	if err := json.Unmarshal(r.body, &evt); err != nil {
		t.Fatal(err)
	}
	if evt.Kind != "staff" || !evt.RegisteredAt.Equal(time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("sự kiện = %+v, muốn kind staff registeredAt = giờ clock", evt)
	}
	// accountId trong sự kiện phải là id của tài khoản chủ shop thật.
	var a *domain.Account
	err := e.tx.Do(context.Background(), func(ctx context.Context) error {
		var err error
		a, err = e.accounts.ByIdentifier(ctx, "chu@minibox.vn")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if evt.AccountID != a.ID() {
		t.Errorf("accountId = %s, muốn id chủ shop %s", evt.AccountID, a.ID())
	}
	body := string(r.body)
	for _, secret := range []string{"chu@minibox.vn", "Chủ shop", token} {
		if strings.Contains(body, secret) {
			t.Errorf("body chứa %q: %s", secret, body)
		}
	}
}

// TestCreateOwnerRerunNoSecondEvent kiểm chạy lại cùng email pending để lấy
// link mới vẫn giữ đúng một dòng sự kiện, không phát lần nữa.
func TestCreateOwnerRerunNoSecondEvent(t *testing.T) {
	e := setup(t)
	e.createOwner(t, "chu@minibox.vn")
	e.clock.Advance(time.Minute)
	e.createOwner(t, "CHU@minibox.vn")
	if rows := staffOutboxRows(t, e); len(rows) != 1 {
		t.Fatalf("outbox sau chạy lại = %d dòng, muốn giữ đúng 1: %+v", len(rows), rows)
	}
}

// TestCreateOwnerEventErrorNoAccount kiểm ghi sự kiện lỗi thì không có tài
// khoản, token kích hoạt, nhật ký hay dòng outbox nào (rollback cùng transaction).
func TestCreateOwnerEventErrorNoAccount(t *testing.T) {
	e := setup(t)
	boom := errors.New("ghi sự kiện hỏng")
	fake := &fakeEventPublisher{err: boom}
	uc := command.NewCreateOwner(e.tx, e.accounts, e.assignments, fake, e.clock)
	out, err := uc.Handle(context.Background(), command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, muốn boom", err)
	}
	if len(fake.events) != 0 {
		t.Fatalf("fake ghi %d sự kiện dù lỗi, muốn 0", len(fake.events))
	}
	if out.ActivationToken != "" {
		t.Fatal("token kích hoạt phải rỗng khi ghi sự kiện lỗi")
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM account WHERE email_normalized = 'chu@minibox.vn'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("tài khoản = %d, muốn 0 khi ghi sự kiện lỗi", n)
	}
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM activation_token").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("activation_token = %d, muốn 0 khi ghi sự kiện lỗi", n)
	}
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_log").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("audit_log = %d, muốn 0 khi ghi sự kiện lỗi", n)
	}
	if rows := staffOutboxRows(t, e); len(rows) != 0 {
		t.Fatalf("outbox = %d dòng, muốn 0: %+v", len(rows), rows)
	}
}

// TestCreateOwnerExistsNoExtraEvent kiểm ErrOwnerExists không thêm sự kiện:
// thử email khác và thử lại sau kích hoạt đều giữ đúng một dòng.
func TestCreateOwnerExistsNoExtraEvent(t *testing.T) {
	e := setup(t)
	token := e.createOwner(t, "chu@minibox.vn")
	_, err := e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "khac@minibox.vn", DisplayName: "Khác"})
	wantCode(t, err, "owner_exists")
	if rows := staffOutboxRows(t, e); len(rows) != 1 {
		t.Fatalf("outbox sau owner_exists email khác = %d dòng, muốn giữ 1: %+v", len(rows), rows)
	}
	if err := e.activate.Handle(context.Background(), command.ActivateInput{Token: token, Password: strongPassword}); err != nil {
		t.Fatal(err)
	}
	_, err = e.create.Handle(context.Background(), command.CreateOwnerInput{Email: "chu@minibox.vn", DisplayName: "Chủ shop"})
	wantCode(t, err, "owner_exists")
	if rows := staffOutboxRows(t, e); len(rows) != 1 {
		t.Fatalf("outbox sau owner_exists đã kích hoạt = %d dòng, muốn giữ 1: %+v", len(rows), rows)
	}
}

func TestCreateOwnerConcurrentDifferentEmailsCreatesOne(t *testing.T) {
	e := setup(t)
	emails := []string{"mot@minibox.vn", "hai@minibox.vn"}
	errs := make([]error, len(emails))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, email := range emails {
		wg.Go(func() {
			<-start
			_, errs[i] = e.create.Handle(context.Background(), command.CreateOwnerInput{Email: email, DisplayName: "X"})
		})
	}
	close(start)
	wg.Wait()
	ok, exists := 0, 0
	for _, err := range errs {
		var ae *apperr.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ae) && ae.Code == "owner_exists" && ae.Kind == apperr.Conflict:
			exists++
		default:
			t.Fatalf("lỗi không mong đợi: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("thành công = %d, muốn đúng 1 (owner_exists = %d)", ok, exists)
	}
	if exists != 1 {
		t.Fatalf("owner_exists = %d, muốn đúng 1 (thành công = %d)", exists, ok)
	}
	if n := e.countStaff(t); n != 1 {
		t.Fatalf("staff = %d, muốn 1", n)
	}
}
