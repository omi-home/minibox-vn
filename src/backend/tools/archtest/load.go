// Package archtest kiểm luật phụ thuộc giữa các gói của backend.
package archtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Load chạy go list tại dir và trả mọi gói của module minibox.
func Load(dir string) ([]Package, error) {
	if err := trackSources(dir); err != nil {
		return nil, fmt.Errorf("duyệt mã nguồn tại %s: %w", dir, err)
	}
	cmd := exec.Command("go", "list", "-deps", "-json", "./...")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list tại %s: %w: %s", dir, err, strings.TrimSpace(stderr.String()))
	}
	return parse(&stdout)
}

// trackSources mở mọi thư mục, file .go và go.mod dưới dir mà không đọc nội dung.
// Cache của go test chỉ theo dõi những gì chính tiến trình test mở bằng gói os,
// không thấy file mà go list đọc; thiếu bước này, test đạt giả từ cache sau khi
// mã nguồn đổi. Mở thư mục giúp Go thấy file thêm, sửa, xóa; mở từng file giúp
// Go không cache khi file vừa đổi dưới 2 giây. Trừ thư mục gốc (có thể tên ".."),
// bỏ qua những gì go list ./... không đọc: testdata và tên bắt đầu bằng "." hay "_".
func trackSources(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		name := d.Name()
		ignored := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		if d.IsDir() {
			if ignored || name == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if ignored || (filepath.Ext(name) != ".go" && name != "go.mod") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		return f.Close()
	})
}

// parse đọc chuỗi JSON của go list từ r và trả các gói của module minibox.
func parse(r io.Reader) ([]Package, error) {
	var pkgs []Package
	dec := json.NewDecoder(r)
	for dec.More() {
		var raw struct {
			ImportPath string
			Imports    []string
			Deps       []string
		}
		if err := dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("đọc go list: %w", err)
		}
		if !isModule(raw.ImportPath) {
			continue
		}
		pkgs = append(pkgs, Package{ImportPath: raw.ImportPath, Imports: raw.Imports, Deps: raw.Deps})
	}
	return pkgs, nil
}
