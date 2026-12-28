// Package main chứa lệnh sinh service mới từ mẫu templates/service.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// serviceNamePattern là mẫu tên service hợp lệ: chữ thường, số, gạch dưới.
var serviceNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// goKeywords là các từ khóa của Go; tên service trùng từ khóa không sinh được.
var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true,
	"continue": true, "default": true, "else": true, "fallthrough": true,
	"for": true, "func": true, "go": true, "goto": true, "if": true,
	"import": true, "interface": true, "map": true, "package": true,
	"range": true, "return": true, "select": true, "struct": true,
	"switch": true, "type": true, "var": true,
}

// validateName kiểm tên service có sinh được hay không.
func validateName(name string) error {
	if !serviceNamePattern.MatchString(name) {
		return fmt.Errorf("tên service %q không khớp %s", name, serviceNamePattern.String())
	}
	if goKeywords[name] {
		return fmt.Errorf("tên service %q là từ khóa Go", name)
	}
	return nil
}

// pascalName đổi tên snake_case thành PascalCase cho định danh Go đã xuất.
func pascalName(name string) string {
	var b strings.Builder
	for _, part := range strings.Split(name, "_") {
		if part == "" {
			continue
		}
		r := []rune(part)
		r[0] = unicode.ToUpper(r[0])
		b.WriteString(string(r))
	}
	return b.String()
}

// lowerCamelName đổi tên snake_case thành lowerCamelCase cho định danh
// không xuất: stock_item thành stockItem.
func lowerCamelName(name string) string {
	p := pascalName(name)
	if p == "" {
		return p
	}
	return strings.ToLower(p[:1]) + p[1:]
}

// rename đổi mọi token mẫu trong s: đường go:generate của file gen trỏ tới
// contracts/openapi của service mới ở gốc repo, đường import
// templates/service thành services/<name>, Sample thành PascalCase của
// name, sample đứng trước chữ hoa (như sampleItemFromRow) thành
// lowerCamelCase của name, sample còn lại thành name. Thứ tự quan trọng:
// thay đường dẫn dài và sample trước chữ hoa trước. Dòng ghi chú chép mẫu ở đầu
// file gen bị bỏ khỏi bản sinh ra.
func rename(s, name string) string {
	s = strings.ReplaceAll(s, "// Khi chép mẫu: đổi đường dẫn hợp đồng ở dòng go:generate thành contracts/openapi/<svc>.yaml.\n", "")
	s = strings.ReplaceAll(s, "../../../openapi.yaml",
		"../../../../../../../contracts/openapi/"+name+".yaml")
	s = strings.ReplaceAll(s, "minibox/templates/service", "minibox/services/"+name)
	s = renameSampleBeforeUpper(s, name)
	s = strings.ReplaceAll(s, "Sample", pascalName(name))
	s = strings.ReplaceAll(s, "sample", name)
	return s
}

// renameSampleBeforeUpper đổi "sample" đứng ngay trước chữ hoa thành
// lowerCamelCase của name: sampleItemFromRow với stock_item thành
// stockItemItemFromRow.
func renameSampleBeforeUpper(s, name string) string {
	lower := lowerCamelName(name)
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "sample") && i+6 < len(s) && s[i+6] >= 'A' && s[i+6] <= 'Z' {
			b.WriteString(lower)
			i += 6
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// renamedPath đổi tên file hoặc thư mục theo cùng quy tắc rename.
func renamedPath(rel, name string) string { return rename(rel, name) }

// renameFile đổi tên file hoặc thư mục vào chỗ thật; biến để test gây lỗi
// đổi tên mà không phụ thuộc quyền thư mục.
var renameFile = os.Rename

// createTemp tạo file tạm; biến để test gây lỗi tạo file tạm mà không phụ
// thuộc quyền thư mục.
var createTemp = os.CreateTemp

// checkFree báo lỗi khi path đã tồn tại; path chưa có thì đạt.
func checkFree(path, what string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s đã tồn tại", what)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("kiểm tra %s: %w", what, err)
	}
	return nil
}

// generate chép mẫu thành service mới trong repo và trả danh sách file đã
// tạo (đường tương đối so với repo, dùng dấu /). Mọi file chỉ được dựng
// trong thư mục tạm cùng ổ đĩa; chỉ khi cả thư mục service và file hợp đồng
// đã sẵn sàng mới đổi tên vào chỗ thật, nên lỗi giữa chừng không để lại file
// dở và không đổi file nào đã có.
func generate(repo, name string) (created []string, err error) {
	if err := validateName(name); err != nil {
		return nil, err
	}
	svcRel := "src/backend/services/" + name
	contractRel := "contracts/openapi/" + name + ".yaml"
	svcDir := filepath.Join(repo, filepath.FromSlash(svcRel))
	contract := filepath.Join(repo, filepath.FromSlash(contractRel))
	if err := checkFree(svcDir, "service "+name); err != nil {
		return nil, err
	}
	if err := checkFree(contract, "hợp đồng "+contractRel); err != nil {
		return nil, err
	}

	tmpl := filepath.Join(repo, "src/backend/templates/service")
	if _, err := os.Stat(tmpl); err != nil {
		return nil, fmt.Errorf("đọc mẫu: %w", err)
	}
	servicesDir := filepath.Join(repo, "src/backend/services")
	staging, err := os.MkdirTemp(servicesDir, ".newservice-*")
	if err != nil {
		return nil, fmt.Errorf("tạo thư mục tạm: %w", err)
	}
	var contractStaging string
	defer func() {
		if err != nil {
			_ = os.RemoveAll(staging)
			_ = os.Remove(contractStaging)
		}
	}()
	contractTmp, err := createTemp(servicesDir, ".newservice-contract-*")
	if err != nil {
		return nil, fmt.Errorf("tạo hợp đồng tạm: %w", err)
	}
	contractStaging = contractTmp.Name()
	// Đóng ngay sau khi tạo: trên Windows file đang mở không xoá được.
	if cerr := contractTmp.Close(); cerr != nil {
		return nil, fmt.Errorf("đóng hợp đồng tạm: %w", cerr)
	}
	created, err = buildStaging(tmpl, staging, name)
	if err != nil {
		return nil, err
	}
	if err := writeContractStaging(tmpl, contractStaging, name); err != nil {
		return nil, err
	}
	// Cả hai đã sẵn sàng trong thư mục tạm; giờ mới đổi tên vào chỗ thật.
	// Bước thứ hai lỗi thì gỡ bước thứ nhất.
	if err := renameFile(staging, svcDir); err != nil {
		return nil, fmt.Errorf("đưa service vào chỗ thật: %w", err)
	}
	if err := renameFile(contractStaging, contract); err != nil {
		_ = os.RemoveAll(svcDir)
		return nil, fmt.Errorf("đưa hợp đồng vào chỗ thật: %w", err)
	}
	created = append(created, contractRel)
	slices.Sort(created)
	return created, nil
}

// writeContractStaging đọc openapi.yaml của mẫu, đổi tên thành hợp đồng
// của service mới và ghi vào file tạm theo đường dẫn.
func writeContractStaging(tmpl, contractStaging, name string) error {
	data, err := os.ReadFile(filepath.Join(tmpl, "openapi.yaml"))
	if err != nil {
		return fmt.Errorf("đọc hợp đồng mẫu: %w", err)
	}
	if err := os.WriteFile(contractStaging, []byte(rename(string(data), name)), 0o644); err != nil {
		return fmt.Errorf("ghi hợp đồng tạm: %w", err)
	}
	return nil
}

// buildStaging chép mẫu vào staging, đổi tên file và nội dung, bỏ
// openapi.yaml ở gốc mẫu (file đó thành hợp đồng ở contracts/openapi), và
// trả danh sách đường tương đối so với repo của các file service đã sinh,
// chưa gồm hợp đồng.
func buildStaging(tmpl, staging, name string) ([]string, error) {
	var created []string
	err := filepath.WalkDir(tmpl, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(tmpl, path)
		if err != nil {
			return err
		}
		if rel == "openapi.yaml" {
			return nil
		}
		slash := renamedPath(filepath.ToSlash(rel), name)
		target := filepath.Join(staging, filepath.FromSlash(slash))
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
		if err := os.WriteFile(target, []byte(rename(string(data), name)), 0o644); err != nil {
			return err
		}
		created = append(created, "src/backend/services/"+name+"/"+slash)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("chép mẫu: %w", err)
	}
	return created, nil
}
