package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// goTool chạy lệnh go với args tại dir và trả đầu ra gộp. Lệnh thừa hưởng môi
// trường của test nên dùng chung cache build của Go.
func goTool(dir string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// newGeneratedRepo chép src/backend, contracts và database/bootstrap của repo
// thật vào thư mục tạm, chạy lệnh newservice thật cho name trong bản chép và
// trả đường dẫn src/backend của bản chép.
func newGeneratedRepo(t *testing.T, name string) string {
	t.Helper()
	repo := t.TempDir()
	for _, dir := range []string{"src/backend", "contracts", "database/bootstrap"} {
		copyTree(t, filepath.Join("../../../..", dir), filepath.Join(repo, dir))
	}
	backend := filepath.Join(repo, "src/backend")
	if out, err := goTool(backend, "run", "./tools/newservice", "-n", name); err != nil {
		t.Fatalf("newservice -n %s: %v\n%s", name, err, out)
	}
	return backend
}

// TestGeneratedServicePasses kiểm service vừa sinh qua được go vet, test của
// chính nó và archtest mà không sửa gì, kể cả khi tên là từ khóa SQL (order)
// hoặc có gạch dưới (stock_item).
func TestGeneratedServicePasses(t *testing.T) {
	for _, name := range []string{"demo", "order", "stock_item"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			backend := newGeneratedRepo(t, name)
			for _, args := range [][]string{
				{"vet", "./services/" + name + "/..."},
				{"test", "./services/" + name + "/..."},
				{"test", "./tools/archtest/"},
			} {
				if out, err := goTool(backend, args...); err != nil {
					t.Errorf("go %s: %v\n%s", strings.Join(args, " "), err, out)
				}
			}
		})
	}
}

// TestArchtestCatchesGeneratedViolation kiểm archtest áp luật tầng cho service
// vừa sinh: domain import store thì archtest hỏng và nêu đúng gói vi phạm. File
// thêm vào import store/db vì store import lại domain: vòng import làm go list
// lỗi trước khi luật của archtest chạy.
func TestArchtestCatchesGeneratedViolation(t *testing.T) {
	backend := newGeneratedRepo(t, "demo")
	bad := "package domain\n\nimport _ \"minibox/services/demo/internal/store/db\"\n"
	if err := os.WriteFile(filepath.Join(backend, "services/demo/internal/domain/bad.go"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := goTool(backend, "test", "./tools/archtest/")
	if err == nil {
		t.Fatalf("archtest phải hỏng khi domain import store:\n%s", out)
	}
	if want := "minibox/services/demo/internal/domain: không được import minibox/services/demo/internal/store/db"; !strings.Contains(out, want) {
		t.Errorf("đầu ra archtest thiếu %q:\n%s", want, out)
	}
}
