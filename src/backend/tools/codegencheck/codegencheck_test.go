// Package codegencheck kiểm tra code sinh đã commit khớp với hợp đồng.
package codegencheck

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGeneratedCodeMatchesSpec sinh lại code cho mọi generate.go vào thư mục tạm
// rồi so từng byte với *.gen.go đã commit. Mỗi chỉ thị go:generate phải có dạng
// "... -o <file>.gen.go ..."; test thay <file> bằng đường dẫn tạm.
func TestGeneratedCodeMatchesSpec(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "generate.go" {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("không tìm thấy generate.go nào")
	}
	for _, file := range files {
		dir := filepath.Dir(file)
		rel, _ := filepath.Rel(root, dir)
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, line := range strings.Split(string(src), "\n") {
			rest, ok := strings.CutPrefix(line, "//go:generate ")
			if !ok {
				continue
			}
			args := strings.Fields(rest)
			out := -1
			for i, a := range args {
				if a == "-o" && i+1 < len(args) {
					out = i + 1
				}
			}
			if out < 0 || !strings.HasSuffix(args[out], ".gen.go") {
				t.Errorf("%s: chỉ thị go:generate thiếu -o <file>.gen.go: %q", rel, line)
				continue
			}
			found++
			name := args[out]
			t.Run(filepath.Join(rel, name), func(t *testing.T) {
				tmp := filepath.Join(t.TempDir(), filepath.Base(name))
				args[out] = tmp
				cmd := exec.Command(args[0], args[1:]...)
				cmd.Dir = dir
				if b, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, b)
				}
				got, err := os.ReadFile(tmp)
				if err != nil {
					t.Fatalf("không sinh ra file: %v", err)
				}
				want, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatalf("thiếu file đã commit: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s lệch so với hợp đồng; chạy go generate", name)
				}
			})
		}
		if found == 0 {
			t.Errorf("%s: không có chỉ thị go:generate nào", rel)
		}
	}
}
