// Package contracts chứa hợp đồng sự kiện của identity phát ra.
package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"uuid"
)

// schemaPath trả đường dẫn tới file schema của sự kiện AccountRegistered.
func schemaPath() string {
	_, file, _, _ := runtime.Caller(0)
	// .../src/backend/services/identity/contracts/events_test.go
	// -> ../../../../.. tới gốc repo, rồi contracts/events/...
	root := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..")
	return filepath.Clean(filepath.Join(root, "contracts", "events", "identity.AccountRegistered.v1.schema.json"))
}

// compileSchema biên dịch schema bằng thư viện jsonschema, bật kiểm format
// để uuid và date-time được bắt buộc.
func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	sch, err := c.Compile(schemaPath())
	if err != nil {
		t.Fatalf("biên dịch schema: %v", err)
	}
	return sch
}

// validate kiểm JSON không hợp lệ theo schema; trả lỗi nếu schema từ chối.
func validate(t *testing.T, sch *jsonschema.Schema, data []byte) error {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("đọc JSON: %v", err)
	}
	return sch.Validate(inst)
}

// validPayload là JSON mẫu hợp lệ của sự kiện.
func validPayload() []byte {
	return []byte(`{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","kind":"staff","registeredAt":"2026-12-28T10:00:00Z"}`)
}

func TestStructMatchesSchema(t *testing.T) {
	sch := compileSchema(t)
	e := AccountRegistered{
		AccountID:    uuid.NewV7(),
		Kind:         "customer",
		RegisteredAt: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC),
	}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, sch, data); err != nil {
		t.Errorf("JSON của struct không khớp schema: %v\n%s", err, data)
	}
	// Kiểm tên trường JSON đúng hợp đồng.
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"accountId", "kind", "registeredAt"} {
		if _, ok := m[key]; !ok {
			t.Errorf("thiếu trường %q trong JSON: %s", key, data)
		}
	}
	if len(m) != 3 {
		t.Errorf("số trường JSON = %d, muốn 3: %s", len(m), data)
	}
}

func TestSchemaRejects(t *testing.T) {
	sch := compileSchema(t)
	tests := []struct {
		name string
		json string
	}{
		{"thiếu accountId", `{"kind":"staff","registeredAt":"2026-12-28T10:00:00Z"}`},
		{"thiếu kind", `{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","registeredAt":"2026-12-28T10:00:00Z"}`},
		{"thiếu registeredAt", `{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","kind":"staff"}`},
		{"kind admin", `{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","kind":"admin","registeredAt":"2026-12-28T10:00:00Z"}`},
		{"thêm email", `{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","kind":"staff","registeredAt":"2026-12-28T10:00:00Z","email":"a@example.com"}`},
		{"accountId không phải uuid", `{"accountId":"khong-phai-uuid","kind":"customer","registeredAt":"2026-12-28T10:00:00Z"}`},
		{"registeredAt không phải date-time", `{"accountId":"018e9f2a-3b4c-7d5e-8f6a-1b2c3d4e5f6a","kind":"staff","registeredAt":"2026-12-28"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validate(t, sch, []byte(tt.json)); err == nil {
				t.Errorf("schema không từ chối case %q: %s", tt.name, tt.json)
			}
		})
	}
}

func TestEventName(t *testing.T) {
	if AccountRegisteredV1 != "identity.AccountRegistered.v1" {
		t.Errorf("AccountRegisteredV1 = %q", AccountRegisteredV1)
	}
}

func TestSchemaFile(t *testing.T) {
	data, err := os.ReadFile(schemaPath())
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		`"https://json-schema.org/draft/2020-12/schema"`,
		`"accountId"`, `"kind"`, `"registeredAt"`,
		`"uuid"`, `"date-time"`, `"customer"`, `"staff"`,
		`"additionalProperties": false`,
		`"description"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("schema thiếu %s", want)
		}
	}
	// payload hợp lệ phải được chấp nhận (chống schema luôn từ chối).
	sch := compileSchema(t)
	if err := validate(t, sch, validPayload()); err != nil {
		t.Errorf("payload hợp lệ bị từ chối: %v", err)
	}
}
