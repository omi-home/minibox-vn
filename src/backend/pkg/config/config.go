// Package config đọc cấu hình từ biến môi trường hoặc Docker secret.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// secretsDir là thư mục Docker secret; biến để test đổi được.
var secretsDir = "/run/secrets"

// Get trả giá trị của biến môi trường name; không có thì đọc file
// /run/secrets/<name>. Trả chuỗi rỗng khi cả hai đều thiếu.
func Get(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(secretsDir, name))
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\r\n")
}

// Require trả lỗi liệt kê mọi tên chưa có giá trị, hoặc nil khi đủ cả.
func Require(names ...string) error {
	var missing []string
	for _, n := range names {
		if Get(n) == "" {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("thiếu cấu hình: %s", strings.Join(missing, ", "))
	}
	return nil
}
