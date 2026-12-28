// Package archtest kiểm luật phụ thuộc giữa các gói của backend.
package archtest

import (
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

// Check trả các vi phạm luật phụ thuộc của pkgs, đã sắp xếp. Gói không thuộc
// service nào (kể cả service mẫu) được bỏ qua.
func Check(pkgs []Package) []string {
	var violations []string
	for _, p := range pkgs {
		if root, rel, ok := splitService(p.ImportPath); ok {
			violations = append(violations, checkService(p, root, rel)...)
		}
	}
	slices.Sort(violations)
	return violations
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
