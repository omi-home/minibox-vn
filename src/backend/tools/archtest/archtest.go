// Package archtest kiểm luật phụ thuộc giữa các gói của backend.
package archtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Package là một gói Go cùng các gói nó import trực tiếp (Imports) và phụ
// thuộc bắc cầu (Deps).
type Package struct {
	ImportPath    string
	Imports, Deps []string
}

const (
	modulePrefix = "minibox/"
	pgx          = "github.com/jackc/pgx"
)

// pureDomain là các gói ngoài stdlib mà domain được phụ thuộc.
var pureDomain = []string{"minibox/pkg/apperr", "minibox/pkg/money", "minibox/pkg/quantity"}

// purePkg là các gói pkg thuần chỉ được dùng stdlib và lẫn nhau.
var purePkg = []string{"minibox/pkg/apperr", "minibox/pkg/currentuser", "minibox/pkg/authz"}

// topLevel là các thư mục cấp một hợp lệ của module.
var topLevel = []string{"services", "bff", "pkg", "internal", "tools", "templates"}

// importRule cấm một tầng import trực tiếp: own tính từ gốc service, shared là
// đường dẫn đầy đủ. Cả hai tính luôn các gói con.
type importRule struct {
	text   string
	own    []string
	shared []string
}

var (
	appRule = importRule{
		text: "app không phụ thuộc adapter và hạ tầng",
		own:  []string{"internal/store", "internal/api", "internal/consumer", "internal/integrations"},
		shared: []string{
			pgx,
			"minibox/pkg/httpx",
			"minibox/pkg/authn",
			"minibox/pkg/idempotency",
			"minibox/pkg/outbox",
			"minibox/pkg/inbox",
			"minibox/pkg/rabbitmq",
			"minibox/pkg/migrate",
		},
	}
	entryRule = importRule{
		text:   "api và consumer không dùng store, integrations, pgx",
		own:    []string{"internal/store", "internal/integrations"},
		shared: []string{pgx},
	}
	adapterRule = importRule{
		text: "store và integrations không dùng api, consumer",
		own:  []string{"internal/api", "internal/consumer"},
	}
	importRules = map[string]importRule{
		"app":          appRule,
		"api":          entryRule,
		"consumer":     entryRule,
		"store":        adapterRule,
		"integrations": adapterRule,
	}
)

// Load chạy go list tại dir và trả mọi gói của module minibox.
func Load(dir string) ([]Package, error) {
	cmd := exec.Command("go", "list", "-deps", "-json", "./...")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list tại %s: %w: %s", dir, err, strings.TrimSpace(stderr.String()))
	}
	var pkgs []Package
	dec := json.NewDecoder(&stdout)
	for dec.More() {
		var raw struct {
			ImportPath string
			Imports    []string
			Deps       []string
		}
		if err := dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("đọc go list tại %s: %w", dir, err)
		}
		if !isModule(raw.ImportPath) {
			continue
		}
		pkgs = append(pkgs, Package{ImportPath: raw.ImportPath, Imports: raw.Imports, Deps: raw.Deps})
	}
	return pkgs, nil
}

// Check trả các vi phạm luật phụ thuộc của pkgs, đã sắp xếp. Gói ngoài
// module minibox được bỏ qua.
func Check(pkgs []Package) []string {
	var violations []string
	for _, p := range pkgs {
		if !isModule(p.ImportPath) {
			continue
		}
		if topOf(p.ImportPath) == "" {
			violations = append(violations, p.ImportPath+": ngoài bố cục")
			continue
		}
		if root, rel, ok := splitService(p.ImportPath); ok {
			violations = append(violations, checkService(p, root, rel)...)
			continue
		}
		violations = append(violations, checkOther(p)...)
	}
	slices.Sort(violations)
	return violations
}

// isModule báo cáo path thuộc module minibox.
func isModule(path string) bool {
	return path == "minibox" || strings.HasPrefix(path, modulePrefix)
}

// topOf trả thư mục cấp một của path trong module, hoặc rỗng khi lạ.
func topOf(path string) string {
	if path == "minibox" {
		return ""
	}
	top, _, _ := strings.Cut(strings.TrimPrefix(path, modulePrefix), "/")
	if slices.Contains(topLevel, top) {
		return top
	}
	return ""
}

// checkOther áp luật BFF và pkg cho gói ngoài service.
func checkOther(p Package) []string {
	var violations []string
	forbid := func(imported, rule string) {
		violations = append(violations, p.ImportPath+": không được import "+imported+" ("+rule+")")
	}
	switch topOf(p.ImportPath) {
	case "bff":
		for _, imported := range p.Imports {
			if isBFFBanned(imported) {
				forbid(imported, "bff chỉ dùng contracts của service và không dùng pgx")
			}
		}
	case "pkg":
		if slices.Contains(purePkg, p.ImportPath) {
			for _, dep := range append(slices.Clone(p.Imports), p.Deps...) {
				if !isStdlib(dep) && !slices.Contains(purePkg, dep) {
					forbid(dep, "pkg thuần chỉ dùng stdlib và pkg thuần")
				}
			}
		}
		for _, imported := range p.Imports {
			if isPkgBanned(imported) {
				forbid(imported, "pkg không phụ thuộc services, bff, templates")
			}
		}
	}
	return violations
}

// isBFFBanned báo cáo gói bị cấm với BFF: ruột và database của service, pgx.
func isBFFBanned(imported string) bool {
	if within(imported, pgx) {
		return true
	}
	if _, rel, ok := splitService(imported); ok && rel != "contracts" {
		return true
	}
	return false
}

// isPkgBanned báo cáo gói bị cấm với pkg: services, bff, templates.
func isPkgBanned(imported string) bool {
	for _, prefix := range []string{"minibox/services/", "minibox/bff/", "minibox/templates/"} {
		if strings.HasPrefix(imported, prefix) || imported == strings.TrimSuffix(prefix, "/") {
			return true
		}
	}
	return false
}

// checkService áp luật bố cục, luật của tầng và luật import chéo cho một gói
// của service.
func checkService(p Package, root, rel string) []string {
	var violations []string
	forbid := func(imported, rule string) {
		violations = append(violations, p.ImportPath+": không được import "+imported+" ("+rule+")")
	}
	layer := layerOf(rel)
	switch layer {
	case "":
		violations = append(violations, p.ImportPath+": ngoài bố cục service")
	case "domain":
		for _, dep := range p.Deps {
			if !isStdlib(dep) && !slices.Contains(pureDomain, dep) && !within(dep, root+"/internal/domain") {
				forbid(dep, "domain chỉ dùng stdlib và pkg thuần")
			}
		}
	case "contracts":
		for _, dep := range p.Deps {
			if !isStdlib(dep) {
				forbid(dep, "contracts chỉ dùng stdlib")
			}
		}
	}
	rule := importRules[layer]
	for _, imported := range p.Imports {
		if rule.forbids(root, imported) {
			forbid(imported, rule.text)
		}
		other, otherRel, ok := splitService(imported)
		if ok && other != root && otherRel != "contracts" {
			forbid(imported, "service khác chỉ được dùng qua contracts")
		}
	}
	return violations
}

// forbids báo cáo gói của service tại root có bị cấm import imported không.
func (r importRule) forbids(root, imported string) bool {
	for _, own := range r.own {
		if within(imported, root+"/"+own) {
			return true
		}
	}
	return slices.ContainsFunc(r.shared, func(shared string) bool { return within(imported, shared) })
}

// splitService tách path thành gốc service (services/<svc> hoặc service mẫu)
// và phần còn lại; ok là false khi path không thuộc service nào.
func splitService(path string) (root, rel string, ok bool) {
	parts := strings.SplitN(path, "/", 4)
	if len(parts) < 3 || parts[0]+"/" != modulePrefix {
		return "", "", false
	}
	if parts[1] != "services" && (parts[1] != "templates" || parts[2] != "service") {
		return "", "", false
	}
	if len(parts) == 4 {
		rel = parts[3]
	}
	return strings.Join(parts[:3], "/"), rel, true
}

// layerOf trả tầng của phần đường dẫn rel trong service, hoặc rỗng khi rel nằm
// ngoài bố cục.
func layerOf(rel string) string {
	parts := strings.Split(rel, "/")
	switch {
	case rel == "contracts" || rel == "database":
		return rel
	case len(parts) == 2 && parts[0] == "cmd":
		return "cmd"
	case len(parts) >= 2 && parts[0] == "internal":
		switch parts[1] {
		case "domain", "app", "store", "api", "consumer", "integrations":
			return parts[1]
		}
	}
	return ""
}

// within báo cáo path là gói prefix hoặc gói con của nó.
func within(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// isStdlib báo cáo path là gói của thư viện chuẩn: đoạn đầu không có dấu chấm
// và không thuộc module minibox.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && !strings.HasPrefix(path, modulePrefix)
}
