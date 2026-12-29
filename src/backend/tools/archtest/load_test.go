package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRepository(t *testing.T) {
	pkgs, err := Load("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) < 10 {
		t.Fatalf("Load trả %d gói, muốn ít nhất 10", len(pkgs))
	}
	if got := Check(pkgs); len(got) != 0 {
		t.Errorf("Check(repo) = %q, muốn rỗng", got)
	}
}

func TestLoadFails(t *testing.T) {
	if _, err := Load(t.TempDir()); err == nil {
		t.Error("Load(TempDir không có go.mod) = nil lỗi, muốn lỗi")
	}
}

func TestLoadFailsWhenSourceUnreadable(t *testing.T) {
	dangling := t.TempDir()
	if err := os.Symlink("missing", filepath.Join(dangling, "a.go")); err != nil {
		t.Skipf("máy không tạo được symlink: %v", err)
	}
	for name, dir := range map[string]string{
		"thư mục không tồn tại":  filepath.Join(t.TempDir(), "missing"),
		"file .go không mở được": dangling,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(dir)
			if err == nil || !strings.Contains(err.Error(), "duyệt mã nguồn") {
				t.Errorf("Load = lỗi %v, muốn lỗi duyệt mã nguồn", err)
			}
		})
	}
}

// TestLoadSkipsWhatGoListIgnores đặt symlink .go hỏng, mở là lỗi, ở những chỗ
// go list không đọc.
func TestLoadSkipsWhatGoListIgnores(t *testing.T) {
	for _, file := range []string{
		".#domain.go", "_domain.go", "testdata/bad.go", ".hidden/bad.go", "_hidden/bad.go",
	} {
		t.Run(file, func(t *testing.T) {
			dir := newModule(t)
			path := filepath.Join(dir, demoDomain, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("missing", path); err != nil {
				t.Skipf("máy không tạo được symlink: %v", err)
			}
			if _, err := Load(dir); err != nil {
				t.Errorf("Load = lỗi %v, muốn bỏ qua %s", err, file)
			}
		})
	}
}

func TestParseKeepsOnlyModulePackages(t *testing.T) {
	got, err := parse(strings.NewReader(`{"ImportPath":"minibox/pkg/apperr"} {"ImportPath":"github.com/google/uuid"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []Package{{ImportPath: "minibox/pkg/apperr"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("parse = %+v, muốn %+v", got, want)
	}
}

func TestParseFails(t *testing.T) {
	if _, err := parse(strings.NewReader(`{"ImportPath":"minibox/pkg/apperr"`)); err == nil {
		t.Error("parse(JSON bị cắt dở) = nil lỗi, muốn lỗi")
	}
}

const (
	demoDomain = "services/demo/internal/domain"

	// importStore là file Go của domain vi phạm luật phụ thuộc.
	importStore = "package domain\n\nimport _ \"minibox/services/demo/internal/store/db\"\n"
)

// TestCacheSeesSourceChanges chạy `go test` thật không có cờ: đạt, đạt từ cache,
// rồi phải hỏng ngay sau khi mã nguồn của gói khác vi phạm luật.
func TestCacheSeesSourceChanges(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, file, pkg string }{
		{"sửa file cũ", demoDomain + "/domain.go", demo + "/internal/domain"},
		{"thêm file mới", demoDomain + "/added.go", demo + "/internal/domain"},
		{"thêm thư mục mới", demoDomain + "/added/added.go", demo + "/internal/domain/added"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t)
			if out, err := goTest(t, dir); err != nil {
				t.Fatalf("lần chạy đầu hỏng: %v\n%s", err, out)
			}
			if out, err := goTest(t, dir); err != nil || !strings.Contains(out, "(cached)") {
				t.Fatalf("lần chạy hai không đổi gì: lỗi %v, muốn đạt từ cache\n%s", err, out)
			}

			writeOld(t, dir, tt.file, importStore)

			out, err := goTest(t, dir)
			if err == nil {
				t.Fatalf("go test vẫn đạt sau khi %s vi phạm\n%s", tt.file, out)
			}
			if want := tt.pkg + ": không được import"; !strings.Contains(out, want) {
				t.Errorf("output thiếu %q\n%s", want, out)
			}
		})
	}
}

// TestCacheRejectsFreshSource kiểm Go không cache khi file nguồn vừa đổi dưới
// 2 giây. Giờ sửa đổi ở tương lai giữ file luôn "vừa đổi" dù máy chạy chậm.
func TestCacheRejectsFreshSource(t *testing.T) {
	t.Parallel()
	for _, file := range []string{demoDomain + "/domain.go", "go.mod"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			dir := newModule(t)
			setTime(t, filepath.Join(dir, file), time.Now().Add(time.Hour))
			for range 2 {
				out, err := goTest(t, dir)
				if err != nil {
					t.Fatalf("go test hỏng: %v\n%s", err, out)
				}
				if strings.Contains(out, "(cached)") {
					t.Fatalf("go test dùng cache khi %s vừa đổi\n%s", file, out)
				}
			}
		})
	}
}

// newModule dựng module minibox nhỏ trong thư mục tạm: mã archtest đang kiểm,
// một test gọi Load và Check, và service demo chưa vi phạm luật nào.
func newModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"archtest.go", "load.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		writeOld(t, dir, "tools/archtest/"+name, string(src))
	}
	writeOld(t, dir, "go.mod", "module minibox\n\ngo 1.27.0\n")
	writeOld(t, dir, "tools/archtest/repo_test.go", `package archtest

import "testing"

func TestRepository(t *testing.T) {
	pkgs, err := Load("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range Check(pkgs) {
		t.Error(v)
	}
}
`)
	writeOld(t, dir, demoDomain+"/domain.go", "package domain\n")
	writeOld(t, dir, "services/demo/internal/store/db/db.go", "package db\n")
	return dir
}

// writeOld ghi file name (đường dẫn tính từ dir) với giờ sửa đổi một giờ trước,
// vì Go không cache kết quả khi file đầu vào vừa đổi dưới 2 giây.
func writeOld(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	setTime(t, path, time.Now().Add(-time.Hour))
}

func setTime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// goTest chạy `go test ./tools/archtest/...` tại dir và trả output gộp.
func goTest(t *testing.T, dir string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "./tools/archtest/...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}
