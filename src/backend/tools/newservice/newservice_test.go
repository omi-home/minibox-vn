package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// newRepo tạo repo tạm chứa bản chép của mẫu, go.mod tối thiểu, thư mục
// services và thư mục contracts/openapi trống, để generate và run chạy
// trong t.TempDir().
func newRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpl := filepath.Join(wd, "../../templates/service")
	if _, err := os.Stat(tmpl); err != nil {
		t.Fatalf("mẫu không ở %s: %v", tmpl, err)
	}
	copyTree(t, tmpl, filepath.Join(repo, "src/backend/templates/service"))
	for _, dir := range []string{
		filepath.Join(repo, "src/backend/services"),
		filepath.Join(repo, "contracts/openapi"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gomod := filepath.Join(repo, "src/backend/go.mod")
	if err := os.WriteFile(gomod, []byte("module minibox\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

// copyTree chép cây thư mục src sang dst, giữ nguyên nội dung từng file.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// snapshot tính bản đồ đường dẫn tương đối -> băm SHA-256 của nội dung mọi
// file dưới root, để so trước và sau một lần generate lỗi.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// assertUnchanged kiểm cây thư mục dưới root không đổi so với before.
func assertUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	after := snapshot(t, root)
	if reflect.DeepEqual(before, after) {
		return
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("file mới xuất hiện sau lỗi: %s", path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			t.Errorf("file biến mất sau lỗi: %s", path)
		}
	}
	for path, hash := range before {
		if after[path] != hash {
			t.Errorf("file đổi nội dung sau lỗi: %s", path)
		}
	}
}

// readFile đọc nội dung file path làm text.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// assertContains kiểm nội dung file path chứa đúng chuỗi sub.
func assertContains(t *testing.T, path, sub string) {
	t.Helper()
	if content := readFile(t, path); !strings.Contains(content, sub) {
		t.Errorf("%s không chứa %q", path, sub)
	}
}

// assertNoSample kiểm mọi tên và nội dung dưới root không còn sample hay Sample.
func assertNoSample(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(path, "sample") || strings.Contains(path, "Sample") {
			t.Errorf("đường dẫn còn chứa sample/Sample: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		content := readFile(t, path)
		if strings.Contains(content, "sample") || strings.Contains(content, "Sample") {
			t.Errorf("%s còn chứa sample/Sample", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestGenerateDemo kiểm sinh service demo từ mẫu: đổi tên toàn diện, hợp
// đồng ra contracts/openapi, không chép openapi.yaml vào thư mục service,
// mọi import trỏ về services/demo kể cả file có tag rabbitmq, go:generate
// trỏ tới hợp đồng mới.
func TestGenerateDemo(t *testing.T) {
	repo := newRepo(t)
	// Thêm một file mang tag rabbitmq vào bản chép của mẫu để kiểm import
	// trong file đó cũng được đổi.
	rabbit := filepath.Join(repo, "src/backend/templates/service/cmd/sample/rabbit_test.go")
	content := "//go:build rabbitmq\n\npackage main\n\nimport _ \"minibox/templates/service/internal/api\"\n"
	if err := os.WriteFile(rabbit, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	created, err := generate(repo, "demo")
	if err != nil {
		t.Fatalf("generate demo: %v", err)
	}
	svc := filepath.Join(repo, "src/backend/services/demo")
	for _, rel := range []string{
		"cmd/demo/main.go",
		"cmd/demo/rabbit_test.go",
		"contracts/events.go",
		"database/tables/demo_item.sql",
		"database/scripts/migrations/0001_demo-item.sql",
		"docs/database/demo.md",
		"internal/domain/demo_item.go",
		"internal/store/demo_item_repo.go",
		"internal/store/queries/demo_item.sql",
		"internal/store/queries/demo_item.sql",
	} {
		if _, err := os.Stat(filepath.Join(svc, rel)); err != nil {
			t.Errorf("thiếu file đã sinh %s: %v", rel, err)
		}
	}
	contract := filepath.Join(repo, "contracts/openapi/demo.yaml")
	if _, err := os.Stat(contract); err != nil {
		t.Errorf("thiếu hợp đồng %s: %v", contract, err)
	}
	if _, err := os.Stat(filepath.Join(svc, "openapi.yaml")); !os.IsNotExist(err) {
		t.Errorf("openapi.yaml không được chép vào thư mục service (err=%v)", err)
	}
	assertNoSample(t, svc)
	if c := readFile(t, contract); strings.Contains(c, "sample") || strings.Contains(c, "Sample") {
		t.Errorf("hợp đồng còn chứa sample/Sample: %s", contract)
	}
	assertContains(t, contract, "title: demo")
	assertContains(t, contract, "/demo-items:")

	// Không còn import mẫu; main trỏ tới gói của service mới.
	err = filepath.WalkDir(svc, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.Contains(readFile(t, path), "minibox/templates/service") {
			t.Errorf("%s còn import minibox/templates/service", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, filepath.Join(svc, "cmd/demo/main.go"), `"minibox/services/demo/internal/api"`)
	assertContains(t, filepath.Join(svc, "cmd/demo/rabbit_test.go"), "//go:build rabbitmq")
	assertContains(t, filepath.Join(svc, "cmd/demo/rabbit_test.go"), `"minibox/services/demo/internal/api"`)
	assertContains(t, filepath.Join(svc, "internal/api/gen/generate.go"),
		"../../../../../../../contracts/openapi/demo.yaml")
	assertContains(t, filepath.Join(svc, "contracts/events.go"),
		`const DemoItemCreatedV1 = "demo.DemoItemCreated.v1"`)
	assertContains(t, filepath.Join(svc, "internal/domain/demo_item.go"), "type DemoItem struct")
	assertContains(t, filepath.Join(svc, "internal/api/guard.go"), `"demo.item.read"`)

	for _, want := range []string{
		"contracts/openapi/demo.yaml",
		"src/backend/services/demo/cmd/demo/main.go",
	} {
		found := false
		for _, p := range created {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Errorf("created thiếu %q: %v", want, created)
		}
	}
	for _, p := range created {
		if _, err := os.Stat(filepath.Join(repo, p)); err != nil {
			t.Errorf("created %q không tồn tại trên đĩa: %v", p, err)
		}
	}
}

// TestGenerateStockItem kiểm tên có gạch dưới: kiểu Go StockItem..., schema
// stock_item, queue stock_item.account-registered.
func TestGenerateStockItem(t *testing.T) {
	repo := newRepo(t)
	if _, err := generate(repo, "stock_item"); err != nil {
		t.Fatalf("generate stock_item: %v", err)
	}
	svc := filepath.Join(repo, "src/backend/services/stock_item")
	assertNoSample(t, svc)
	assertContains(t, filepath.Join(svc, "internal/domain/stock_item_item.go"), "type StockItemItem struct")
	assertContains(t, filepath.Join(svc, "cmd/stock_item/main.go"), `const schema = "stock_item"`)
	assertContains(t, filepath.Join(svc, "internal/consumer/account_registered.go"), `"stock_item.account-registered"`)
	assertContains(t, filepath.Join(svc, "contracts/events.go"), `"stock_item.StockItemItemCreated.v1"`)
	contract := filepath.Join(repo, "contracts/openapi/stock_item.yaml")
	assertContains(t, contract, "title: stock_item")
}

// TestGenerateInvalidNames kiểm tên sai mẫu hoặc là từ khóa Go bị từ chối,
// cây thư mục giữ nguyên.
func TestGenerateInvalidNames(t *testing.T) {
	for _, name := range []string{"Demo", "1demo", "demo-x", "", "func"} {
		t.Run("name="+name, func(t *testing.T) {
			repo := newRepo(t)
			before := snapshot(t, repo)
			created, err := generate(repo, name)
			if err == nil {
				t.Fatalf("tên %q phải bị từ chối", name)
			}
			if len(created) != 0 {
				t.Errorf("tên %q: created = %v, muốn rỗng", name, created)
			}
			assertUnchanged(t, repo, before)
		})
	}
}

// TestGenerateExistingService kiểm service đã tồn tại (kể cả thư mục rỗng,
// thứ Rename đè được) thì báo lỗi và không đổi file nào, kể cả không tạo
// hợp đồng.
func TestGenerateExistingService(t *testing.T) {
	repo := newRepo(t)
	dir := filepath.Join(repo, "src/backend/services/demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, repo)
	created, err := generate(repo, "demo")
	if err == nil {
		t.Fatal("service đã tồn tại phải bị từ chối")
	}
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
	if _, err := os.Stat(filepath.Join(repo, "contracts/openapi/demo.yaml")); !os.IsNotExist(err) {
		t.Errorf("hợp đồng không được tạo khi service đã tồn tại (err=%v)", err)
	}
}

// TestGenerateExistingContract kiểm file hợp đồng đã tồn tại thì báo lỗi và
// không đổi file nào, kể cả không tạo thư mục service.
func TestGenerateExistingContract(t *testing.T) {
	repo := newRepo(t)
	contract := filepath.Join(repo, "contracts/openapi/demo.yaml")
	if err := os.WriteFile(contract, []byte("title: demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, repo)
	created, err := generate(repo, "demo")
	if err == nil {
		t.Fatal("hợp đồng đã tồn tại phải bị từ chối")
	}
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
}

// TestGenerateMidWriteFailureLeavesNothing kiểm ghi lỗi giữa chừng (file
// mẫu không đọc được) không để lại file dở nào trong repo.
func TestGenerateMidWriteFailureLeavesNothing(t *testing.T) {
	repo := newRepo(t)
	before := snapshot(t, repo)
	victim := filepath.Join(repo, "src/backend/templates/service/internal/store/sample_item_repo.go")
	if err := os.Chmod(victim, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(victim, 0o644) })

	created, err := generate(repo, "demo")
	if err == nil {
		t.Fatal("đọc file mẫu lỗi giữa chừng phải báo lỗi")
	}
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	if err := os.Chmod(victim, 0o644); err != nil {
		t.Fatal(err)
	}
	assertUnchanged(t, repo, before)
}
