package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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

// TestRunGenerateFailureLeavesNoService kiểm tên không hợp lệ qua lệnh thì
// thoát khác 0 và không tạo file nào.
func TestRunGenerateFailureLeavesNoService(t *testing.T) {
	repo := newRepo(t)
	t.Chdir(filepath.Join(repo, "src/backend"))

	var calls []string
	setGoGenerate(t, nil, &calls)
	before := snapshot(t, repo)
	code, _, _ := runMain(t, "-n", "Demo")
	if code == 0 {
		t.Fatal("tên không hợp lệ phải thoát khác 0")
	}
	if len(calls) != 0 {
		t.Errorf("go generate không được gọi khi sinh lỗi: %v", calls)
	}
	assertUnchanged(t, repo, before)
}

// fileExists báo cáo path có tồn tại dưới dạng file thường.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
