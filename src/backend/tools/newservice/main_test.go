package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// runMain chạy lệnh qua run với args, trả mã thoát và đầu ra.
func runMain(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// setGoGenerate giả lập lệnh go generate: ghi lại args đã gọi và trả err.
func setGoGenerate(t *testing.T, err error, calls *[]string) {
	t.Helper()
	prev := goGenerate
	t.Cleanup(func() { goGenerate = prev })
	goGenerate = func(dir string, pkgs ...string) error {
		*calls = append([]string{dir}, pkgs...)
		return err
	}
}

// TestRunCreatesAndPrintsSteps kiểm lệnh tạo service demo chạy go generate
// trên services/demo rồi in các việc còn lại: khai trong Compose, thêm vào
// RABBITMQ_SERVICES, viết JSON Schema, và thêm vào bootstrap.sql cùng
// run.mjs vì demo chưa có trong 12 service.
func TestRunCreatesAndPrintsSteps(t *testing.T) {
	repo := newRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "src/backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	code, stdout, stderr := runMain(t, "-n", "demo")
	if code != 0 {
		t.Fatalf("code = %d, muốn 0 (stderr %q)", code, stderr)
	}
	if svc := filepath.Join(repo, "src/backend/services/demo/cmd/demo/main.go"); !fileExists(svc) {
		t.Errorf("thiếu %s", svc)
	}
	wantCalls := []string{filepath.Join(repo, "src/backend"), "./services/demo/..."}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Errorf("go generate gọi %v, muốn %v", calls, wantCalls)
	}
	for _, sub := range []string{
		"demo", "go generate", "compose", "RABBITMQ_SERVICES",
		"JSON Schema", "bootstrap.sql", "run.mjs",
	} {
		if !strings.Contains(stdout, sub) {
			t.Errorf("stdout thiếu %q:\n%s", sub, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("stderr = %q, muốn rỗng", stderr)
	}
}

// TestRunExistingServiceNameOmitsBootstrap kiểm service đã có trong 12
// service thật (identity) vẫn tạo được trong repo tạm và stdout không nhắc
// bootstrap.sql hay run.mjs.
func TestRunExistingServiceNameOmitsBootstrap(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	code, stdout, stderr := runMain(t, "-n", "identity")
	if code != 0 {
		t.Fatalf("code = %d, muốn 0 (stderr %q)", code, stderr)
	}
	for _, sub := range []string{"RABBITMQ_SERVICES", "JSON Schema"} {
		if !strings.Contains(stdout, sub) {
			t.Errorf("stdout thiếu %q:\n%s", sub, stdout)
		}
	}
	for _, sub := range []string{"bootstrap.sql", "run.mjs"} {
		if strings.Contains(stdout, sub) {
			t.Errorf("stdout không được nhắc %q với service đã có trong 12 service:\n%s", sub, stdout)
		}
	}
}

// TestRunMissingName kiểm thiếu cờ -n thì thoát khác 0, không tạo file nào.
func TestRunMissingName(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	before := snapshot(t, repo)
	code, stdout, stderr := runMain(t)
	if code == 0 {
		t.Fatalf("thiếu -n phải thoát khác 0 (stdout %q)", stdout)
	}
	if len(calls) != 0 {
		t.Errorf("go generate không được gọi khi thiếu -n: %v", calls)
	}
	assertUnchanged(t, repo, before)
	if !strings.Contains(stderr, "-n") && !strings.Contains(stdout, "-n") {
		t.Errorf("thông báo phải nêu cờ -n (stdout %q, stderr %q)", stdout, stderr)
	}
}

// TestRunGenerateError kiểm go generate lỗi thì thoát 1 và nêu lỗi, service
// đã tạo vẫn còn để sửa tay.
func TestRunGenerateError(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, errors.New("lỗi sinh mã"), &calls)
	code, _, stderr := runMain(t, "-n", "demo")
	if code != 1 {
		t.Fatalf("go generate lỗi: code = %d, muốn 1", code)
	}
	if !strings.Contains(stderr, "lỗi sinh mã") {
		t.Errorf("stderr thiếu lỗi go generate: %q", stderr)
	}
	if svc := filepath.Join(repo, "src/backend/services/demo/cmd/demo/main.go"); !fileExists(svc) {
		t.Errorf("service đã tạo phải còn để sửa tay, thiếu %s", svc)
	}
}

// TestRunInvalidNameLeavesNothing kiểm tên không hợp lệ qua lệnh thì thoát
// 1, thông báo nêu nguyên nhân, và không tạo file nào.
func TestRunInvalidNameLeavesNothing(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	before := snapshot(t, repo)
	code, _, stderr := runMain(t, "-n", "Demo")
	if code != 1 {
		t.Fatalf("code = %d, muốn 1 (stderr %q)", code, stderr)
	}
	if !strings.Contains(stderr, "không khớp") {
		t.Errorf("stderr thiếu nguyên nhân tên sai: %q", stderr)
	}
	if len(calls) != 0 {
		t.Errorf("go generate không được gọi khi sinh lỗi: %v", calls)
	}
	assertUnchanged(t, repo, before)
}

// TestRunUnknownFlag kiểm cờ lạ thì thoát 2, thông báo nêu cờ, không gọi
// go generate và không tạo file nào.
func TestRunUnknownFlag(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	before := snapshot(t, repo)
	code, stdout, stderr := runMain(t, "-x")
	if code != 2 {
		t.Fatalf("code = %d, muốn 2 (stdout %q, stderr %q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "-x") && !strings.Contains(stdout, "-x") {
		t.Errorf("thông báo phải nêu cờ lạ -x (stdout %q, stderr %q)", stdout, stderr)
	}
	if len(calls) != 0 {
		t.Errorf("go generate không được gọi với cờ lạ: %v", calls)
	}
	assertUnchanged(t, repo, before)
}

// TestRunNoRepoRoot kiểm thư mục không có src/backend/go.mod thì thoát 1,
// thông báo nêu go.mod, không tạo file nào.
func TestRunNoRepoRoot(t *testing.T) {
	repo := newRepo(t)
	// Gỡ go.mod để không còn gốc repo từ thư mục làm việc trở lên trong
	// cây tạm; thư mục làm việc là chính repo tạm (không có go.mod ở đây
	// hay cấp trên trong cây tạm).
	if err := os.Remove(filepath.Join(repo, "src/backend/go.mod")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)

	var calls []string
	setGoGenerate(t, nil, &calls)
	before := snapshot(t, repo)
	code, _, stderr := runMain(t, "-n", "demo")
	if code != 1 {
		t.Fatalf("code = %d, muốn 1 (stderr %q)", code, stderr)
	}
	if !strings.Contains(stderr, "go.mod") {
		t.Errorf("stderr thiếu nguyên nhân thiếu go.mod: %q", stderr)
	}
	if len(calls) != 0 {
		t.Errorf("go generate không được gọi khi thiếu go.mod: %v", calls)
	}
	assertUnchanged(t, repo, before)
}

// TestTwelveServicesMatchesRunMjs đọc database/bootstrap/run.mjs của repo
// thật và so danh sách SERVICES với twelveServices.
func TestTwelveServicesMatchesRunMjs(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	runMjs := filepath.Join(wd, "../../../../database/bootstrap/run.mjs")
	content := readFile(t, runMjs)
	start := strings.Index(content, "const SERVICES = [")
	if start < 0 {
		t.Fatalf("%s thiếu const SERVICES", runMjs)
	}
	rest := content[start:]
	end := strings.Index(rest, "];")
	if end < 0 {
		t.Fatalf("%s: danh sách SERVICES không đóng", runMjs)
	}
	block := rest[:end]
	got := regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(block, -1)
	var gotNames []string
	for _, m := range got {
		gotNames = append(gotNames, m[1])
	}
	if !reflect.DeepEqual(gotNames, twelveServices) {
		t.Errorf("SERVICES trong run.mjs = %v, twelveServices = %v", gotNames, twelveServices)
	}
}

// guardPermissions đọc internal/api/guard.go của service vừa sinh và trả
// các mã quyền khai bằng hằng (= "..."), theo thứ tự xuất hiện. Test so
// dòng quyền trong stdout với các mã này thay vì chép cứng, để khi mẫu
// đổi quyền thì test báo lệch thay vì âm thầm khớp mã cũ.
func guardPermissions(t *testing.T, guardPath string) []string {
	t.Helper()
	content := readFile(t, guardPath)
	matches := regexp.MustCompile(`=\s*"([^"]+)"`).FindAllStringSubmatch(content, -1)
	var codes []string
	for _, m := range matches {
		codes = append(codes, m[1])
	}
	return codes
}

// TestRunPrintsPermissionStep kiểm stdout luôn nhắc thêm hai mã quyền của
// service vừa tạo vào danh mục quyền của identity
// (services/identity/internal/domain/permission.go) và vào vai trò bằng
// một migration mới của identity, cho cả tên ngoài 12 service (demo) lẫn
// tên trong 12 service (identity). Mã quyền kỳ vọng lấy từ hằng trong
// guard.go của service vừa sinh, không chép cứng.
func TestRunPrintsPermissionStep(t *testing.T) {
	for _, name := range []string{"demo", "identity"} {
		t.Run(name, func(t *testing.T) {
			repo := newRepo(t)
			t.Chdir(filepath.Join(repo, "src/backend"))

			var calls []string
			setGoGenerate(t, nil, &calls)
			code, stdout, stderr := runMain(t, "-n", name)
			if code != 0 {
				t.Fatalf("code = %d, muốn 0 (stderr %q)", code, stderr)
			}
			codes := guardPermissions(t, filepath.Join(repo, "src/backend/services", name, "internal/api/guard.go"))
			if len(codes) != 2 {
				t.Fatalf("guard.go của %s: mã quyền = %v, muốn 2 mã", name, codes)
			}
			for _, perm := range codes {
				if !strings.Contains(stdout, perm) {
					t.Errorf("stdout thiếu mã quyền %q lấy từ guard.go:\n%s", perm, stdout)
				}
			}
			for _, sub := range []string{"services/identity/internal/domain/permission.go", "migration"} {
				if !strings.Contains(stdout, sub) {
					t.Errorf("stdout thiếu %q:\n%s", sub, stdout)
				}
			}
		})
	}
}

// fileExists báo cáo path có tồn tại dưới dạng file thường.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
