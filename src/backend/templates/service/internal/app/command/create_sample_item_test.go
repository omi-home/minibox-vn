// Khi chép mẫu: thay dữ liệu, sự kiện và nhật ký mong đợi bằng của use case mới.

package command_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"uuid"

	"minibox/internal/pgtest"
	"minibox/pkg/apperr"
	"minibox/pkg/audit"
	"minibox/pkg/migrate"
	"minibox/pkg/uow"
	"minibox/templates/service/contracts"
	"minibox/templates/service/database"
	"minibox/templates/service/internal/app"
	"minibox/templates/service/internal/app/command"
	"minibox/templates/service/internal/domain"
	"minibox/templates/service/internal/store"
)

// fixedClock là đồng hồ đứng yên.
type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

var now = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

var errBoom = errors.New("boom")

// Các adapter dưới đây ghi thật rồi báo lỗi, để thấy transaction có rollback phần đã ghi.
type (
	failingItems  struct{ app.SampleItemRepository }
	failingEvents struct{ app.EventPublisher }
	failingAudit  struct{ app.Auditor }
)

func (f failingItems) Add(ctx context.Context, item *domain.SampleItem) error {
	return errors.Join(f.SampleItemRepository.Add(ctx, item), errBoom)
}

func (f failingEvents) SampleItemCreated(ctx context.Context, e contracts.SampleItemCreated) error {
	return errors.Join(f.EventPublisher.SampleItemCreated(ctx, e), errBoom)
}

func (f failingAudit) Write(ctx context.Context, e audit.Entry) error {
	return errors.Join(f.Auditor.Write(ctx, e), errBoom)
}

func setup(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	db := pgtest.New(t, "sample")
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("sample"), "sample", scripts); err != nil {
		t.Fatalf("migrate sample: %v", err)
	}
	pool, err := pgxpool.New(ctx, db.AppURL("sample"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// wantEmpty kiểm không còn dữ liệu, sự kiện hay nhật ký nào.
func wantEmpty(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var items, events, audits int
	if err := pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM sample_item),
		(SELECT count(*) FROM outbox), (SELECT count(*) FROM audit_log)`).Scan(&items, &events, &audits); err != nil {
		t.Fatal(err)
	}
	if items != 0 || events != 0 || audits != 0 {
		t.Errorf("sample_item, outbox, audit_log = %d, %d, %d dòng; muốn đều 0", items, events, audits)
	}
}

// TestCreateSampleItem kiểm nội dung của dữ liệu, sự kiện và nhật ký.
func TestCreateSampleItem(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	id, err := command.NewCreateSampleItem(uow.New(pool), store.NewSampleItemRepo(pool), store.NewEventPublisher(), audit.Writer{}, fixedClock(now)).
		Handle(ctx, "  Hộp Ánh  ")
	if err != nil {
		t.Fatal(err)
	}

	var gotID, eventID, targetID uuid.UUID
	var name, event, action, kind, targetName string
	var created, eventAt time.Time
	var before, after []string
	if err := pool.QueryRow(ctx, `SELECT id, name, created_at FROM sample_item`).Scan(&gotID, &name, &created); err != nil {
		t.Fatal(err)
	}
	if gotID != id || name != "Hộp Ánh" || !created.Equal(now) {
		t.Errorf("sample_item = %s %q %v, muốn %s %q %v", gotID, name, created, id, "Hộp Ánh", now)
	}
	if err := pool.QueryRow(ctx, `SELECT event_name, (body->>'itemId')::uuid, (body->>'createdAt')::timestamptz FROM outbox`).
		Scan(&event, &eventID, &eventAt); err != nil {
		t.Fatal(err)
	}
	if event != "sample.SampleItemCreated.v1" || eventID != id || !eventAt.Equal(now) {
		t.Errorf("outbox = %s %s %v, muốn sự kiện của %s lúc %v", event, eventID, eventAt, id, now)
	}
	if err := pool.QueryRow(ctx, `SELECT action, target_kind, target_id, target_name, before_values, after_values FROM audit_log`).
		Scan(&action, &kind, &targetID, &targetName, &before, &after); err != nil {
		t.Fatal(err)
	}
	if action != "sample_item_created" || kind != "sample_item" || targetID != id || targetName != "Hộp Ánh" ||
		len(before) != 0 || !slices.Equal(after, []string{"Hộp Ánh"}) {
		t.Errorf("audit_log = %s %s %s %q %v %v", action, kind, targetID, targetName, before, after)
	}
}

// TestCreateSampleItemRejectsName kiểm tên sai bị từ chối và không ghi gì.
func TestCreateSampleItemRejectsName(t *testing.T) {
	pool := setup(t)
	create := command.NewCreateSampleItem(uow.New(pool), store.NewSampleItemRepo(pool), store.NewEventPublisher(), audit.Writer{}, fixedClock(now))
	for _, name := range []string{"   ", strings.Repeat("Đ", 101)} {
		id, err := create.Handle(context.Background(), name)
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Kind != apperr.Validation || ae.Code != "sample_item_name_invalid" || id != (uuid.UUID{}) {
			t.Errorf("%q: %s, %v; muốn sample_item_name_invalid", name, id, err)
		}
	}
	wantEmpty(t, pool)
}

// TestCreateSampleItemRollsBack kiểm lỗi ở bất kỳ bước nào cũng được trả ra và không để lại gì.
func TestCreateSampleItemRollsBack(t *testing.T) {
	pool := setup(t)
	items, events, auditor := app.SampleItemRepository(store.NewSampleItemRepo(pool)), app.EventPublisher(store.NewEventPublisher()), app.Auditor(audit.Writer{})
	for _, c := range []struct {
		name    string
		items   app.SampleItemRepository
		events  app.EventPublisher
		auditor app.Auditor
	}{
		{"lưu dữ liệu lỗi", failingItems{items}, events, auditor},
		{"phát sự kiện lỗi", items, failingEvents{events}, auditor},
		{"ghi nhật ký lỗi", items, events, failingAudit{auditor}},
	} {
		t.Run(c.name, func(t *testing.T) {
			id, err := command.NewCreateSampleItem(uow.New(pool), c.items, c.events, c.auditor, fixedClock(now)).
				Handle(context.Background(), "Đức")
			if !errors.Is(err, errBoom) || id != (uuid.UUID{}) {
				t.Errorf("Handle = %s, %v; muốn id rỗng và boom", id, err)
			}
			wantEmpty(t, pool)
		})
	}
}
