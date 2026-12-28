// Command newservice chép mẫu templates/service thành service mới trong
// src/backend/services, tạo contracts/openapi/<svc>.yaml, chạy go generate
// cho service mới rồi in các bước còn phải làm tay. Chạy từ src/backend:
//
//	go run ./tools/newservice -n <svc>
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// twelveServices là 12 service thật đã có schema trong bootstrap.sql và
// run.mjs; tên ngoài danh sách này cần thêm tay vào cả hai file.
var twelveServices = []string{
	"identity", "catalog", "content", "order", "payment", "minixu",
	"inventory", "farm", "purchasing", "finance", "support", "localization",
}

// goGenerate chạy go generate; biến để test giả lập.
var goGenerate = func(dir string, pkgs ...string) error {
	cmd := exec.Command("go", append([]string{"generate"}, pkgs...)...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go generate %s: %w", strings.Join(pkgs, " "), err)
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run chạy lệnh theo args và trả mã thoát. Kết quả ghi ra stdout; lỗi ghi
// ra stderr.
func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("newservice", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	name := fl.String("n", "", "tên service mới, khớp ^[a-z][a-z0-9_]*$")
	if err := fl.Parse(args); err != nil {
		fmt.Fprintf(stderr, "lỗi đọc tham số: %v\n", err)
		return 2
	}
	if *name == "" {
		fmt.Fprintln(stderr, "thiếu cờ -n <svc>")
		return 2
	}
	repo, err := findRepo()
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	created, err := generate(repo, *name)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	backend := filepath.Join(repo, "src/backend")
	if err := goGenerate(backend, "./services/"+*name+"/..."); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	printRemaining(stdout, *name, created)
	return 0
}

// findRepo đi lên từ thư mục làm việc tới thư mục chứa src/backend/go.mod;
// lệnh chạy từ src/backend nên repo là hai cấp trên.
func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("lấy thư mục làm việc: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "src/backend/go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("không tìm thấy gốc repo (thiếu src/backend/go.mod) từ %s", dir)
		}
		dir = parent
	}
}

// printRemaining in các việc còn phải làm tay sau khi sinh xong.
func printRemaining(w io.Writer, name string, created []string) {
	fmt.Fprintf(w, "Đã tạo service %s (%d file), gồm contracts/openapi/%s.yaml.\n", name, len(created), name)
	fmt.Fprintln(w, "Đã chạy go generate cho service mới.")
	fmt.Fprintln(w, "Còn phải làm tay:")
	fmt.Fprintf(w, "- Khai service %s trong deploy/compose.yaml (image, secret RABBITMQ_URL, DATABASE_URL).\n", name)
	fmt.Fprintf(w, "- Thêm %q vào RABBITMQ_SERVICES trong scripts/lib/devSecrets.mjs.\n", name)
	fmt.Fprintf(w, "- Viết JSON Schema cho sự kiện của %s trong contracts/events/ (%s.<Event>.v1.schema.json) rồi chạy lại go generate.\n", name, name)
	fmt.Fprintf(w, "- Thêm hai mã quyền %s.item.read, %s.item.manage vào danh mục quyền của identity (services/identity/internal/domain/permission.go) và vào vai trò bằng một migration mới của identity.\n", name, name)
	if !slices.Contains(twelveServices, name) {
		fmt.Fprintf(w, "- Thêm %q vào danh sách schema trong database/bootstrap/bootstrap.sql và SERVICES trong database/bootstrap/run.mjs.\n", name)
	}
}
