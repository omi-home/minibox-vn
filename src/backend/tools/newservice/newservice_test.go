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

// openFDs đếm các fd trong /proc/self/fd đang mở vào một file trong repo;
// không có /proc (không phải Linux) thì trả -1 để bỏ qua phép kiểm.
func openFDs(t *testing.T, repo string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1
	}
	prefix := repo + string(os.PathSeparator)
	count := 0
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, prefix) {
			count++
		}
	}
	return count
}

// assertNoStaging kiểm services/ không còn thư mục tạm .newservice-* nào;
// snapshot chỉ liệt kê file nên thư mục tạm rỗng sót lại không hiện ở đó.
func assertNoStaging(t *testing.T, repo string) {
	t.Helper()
	services := filepath.Join(repo, "src/backend/services")
	entries, err := os.ReadDir(services)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".newservice") {
			t.Errorf("còn sót thư mục/file tạm %s trong services/", e.Name())
		}
	}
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

// assertErrContains kiểm err không nil và nêu đúng nguyên nhân sub.
func assertErrContains(t *testing.T, err error, sub string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, muốn lỗi nêu %q", sub)
	}
	if !strings.Contains(err.Error(), sub) {
		t.Errorf("err = %q, muốn nêu %q", err.Error(), sub)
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
		"internal/app/command/create_demo_item.go",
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
	if c := readFile(t, filepath.Join(svc, "internal/api/gen/generate.go")); strings.Contains(c, "Khi chép mẫu") {
		t.Errorf("file gen sinh ra còn giữ dòng ghi chú chép mẫu:\n%s", c)
	}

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
	// sample đứng trước chữ hoa đổi thành lowerCamel của tên.
	assertContains(t, filepath.Join(svc, "internal/store/stock_item_item_repo.go"), "func stockItemItemFromRow")
	assertContains(t, filepath.Join(svc, "database/database_test.go"), "stockItemCols")
	assertContains(t, filepath.Join(svc, "database/database_test.go"), "stockItemScripts")
}

// TestGenerateInvalidNames kiểm tên sai mẫu hoặc là từ khóa Go bị từ chối
// với lỗi nêu đúng nguyên nhân, cây thư mục giữ nguyên.
func TestGenerateInvalidNames(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"Demo", "không khớp"},
		{"1demo", "không khớp"},
		{"demo-x", "không khớp"},
		{"", "không khớp"},
		{"func", "từ khóa Go"},
	}
	for _, tc := range cases {
		t.Run("name="+tc.name, func(t *testing.T) {
			repo := newRepo(t)
			before := snapshot(t, repo)
			created, err := generate(repo, tc.name)
			assertErrContains(t, err, tc.want)
			if len(created) != 0 {
				t.Errorf("tên %q: created = %v, muốn rỗng", tc.name, created)
			}
			assertUnchanged(t, repo, before)
		})
	}
}

// TestGenerateExistingService kiểm service đã tồn tại thì báo lỗi nêu
// nguyên nhân, không đổi file nào, kể cả không tạo hợp đồng.
func TestGenerateExistingService(t *testing.T) {
	repo := newRepo(t)
	dir := filepath.Join(repo, "src/backend/services/demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, repo)
	created, err := generate(repo, "demo")
	assertErrContains(t, err, "đã tồn tại")
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
	if _, err := os.Stat(filepath.Join(repo, "contracts/openapi/demo.yaml")); !os.IsNotExist(err) {
		t.Errorf("hợp đồng không được tạo khi service đã tồn tại (err=%v)", err)
	}
}

// TestGenerateExistingContract kiểm file hợp đồng đã tồn tại thì báo lỗi
// nêu nguyên nhân và không đổi file nào, kể cả không tạo thư mục service.
func TestGenerateExistingContract(t *testing.T) {
	repo := newRepo(t)
	contract := filepath.Join(repo, "contracts/openapi/demo.yaml")
	if err := os.WriteFile(contract, []byte("title: demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, repo)
	created, err := generate(repo, "demo")
	assertErrContains(t, err, "đã tồn tại")
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
}

// TestGenerateMidWriteFailureLeavesNothing kiểm ghi lỗi giữa chừng không
// để lại file dở nào trong repo. Lỗi gây bằng va chạm file/thư mục trong
// bản chép mẫu (một file mẫu và thư mục mẫu cùng đích sau đổi tên): ghi
// lỗi ở mọi quyền và hệ điều hành, không cần chmod hay t.Skip.
func TestGenerateMidWriteFailureLeavesNothing(t *testing.T) {
	repo := newRepo(t)
	// Thư mục demo_item_repo.go được tạo trước trong bản chép mẫu: sau đổi
	// tên nó cùng đích với file sample_item_repo.go, nên os.WriteFile lên
	// đích đó lỗi giữa chừng ở mọi quyền và hệ điều hành.
	clashDir := filepath.Join(repo, "src/backend/templates/service/internal/store/demo_item_repo.go")
	if err := os.MkdirAll(clashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clashDir, "inner.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, repo)
	fdsBefore := openFDs(t, repo)

	created, err := generate(repo, "demo")
	// Đếm fd ngay khi generate vừa trả, trước mọi phép kiểm khác: khi
	// buildStaging lỗi trên Windows, file tạm của hợp đồng vẫn đang mở nên
	// không xoá được và nằm lại trong services/. Trên Linux file đang mở
	// vẫn xoá được, nên đếm fd còn mở vào repo để bắt đúng lỗi đó.
	fdsAfter := openFDs(t, repo)
	assertErrContains(t, err, "chép mẫu")
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
	if fdsBefore >= 0 && fdsAfter != fdsBefore {
		t.Errorf("generate lỗi để lại fd đang mở vào repo: trước %d, sau %d", fdsBefore, fdsAfter)
	}
}

// TestGenerateContractRenameFailure kiểm đổi tên lần thứ hai (file hợp
// đồng) lỗi thì thư mục service vừa đưa vào bị gỡ, cây thư mục không đổi.
// Lỗi gây qua renameFile giả lập, chạy được cả khi là root và trên Windows.
func TestGenerateContractRenameFailure(t *testing.T) {
	repo := newRepo(t)
	before := snapshot(t, repo)

	calls := 0
	prev := renameFile
	t.Cleanup(func() { renameFile = prev })
	renameFile = func(oldpath, newpath string) error {
		calls++
		if calls == 2 {
			return fmt.Errorf("giả lập lỗi đổi tên hợp đồng")
		}
		return os.Rename(oldpath, newpath)
	}

	created, err := generate(repo, "demo")
	assertErrContains(t, err, "đưa hợp đồng vào chỗ thật")
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	if _, err := os.Stat(filepath.Join(repo, "src/backend/services/demo")); !os.IsNotExist(err) {
		t.Errorf("thư mục service phải bị gỡ khi đổi tên hợp đồng lỗi (err=%v)", err)
	}
	assertUnchanged(t, repo, before)
}

// TestGenerateContractTempFailure kiểm tạo file tạm hợp đồng lỗi thì
// thư mục tạm của service bị gỡ, cây thư mục không đổi. Lỗi gây qua
// createTemp giả lập, chạy được cả khi là root và trên Windows.
func TestGenerateContractTempFailure(t *testing.T) {
	repo := newRepo(t)
	before := snapshot(t, repo)

	prev := createTemp
	t.Cleanup(func() { createTemp = prev })
	createTemp = func(dir, pattern string) (*os.File, error) {
		return nil, fmt.Errorf("giả lập lỗi tạo file tạm hợp đồng")
	}

	created, err := generate(repo, "demo")
	assertErrContains(t, err, "tạo hợp đồng tạm")
	if len(created) != 0 {
		t.Errorf("created = %v, muốn rỗng", created)
	}
	assertUnchanged(t, repo, before)
	assertNoStaging(t, repo)
}
