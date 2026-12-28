package archtest

import (
	"slices"
	"testing"
)

const (
	demo = "minibox/services/demo"
	tmpl = "minibox/templates/service"

	ruleDomain    = "domain chỉ dùng stdlib và pkg thuần"
	ruleContracts = "contracts chỉ dùng stdlib"
	ruleApp       = "app không phụ thuộc adapter và hạ tầng"
	ruleEntry     = "api và consumer không dùng store, integrations, pgx"
	ruleAdapter   = "store và integrations không dùng api, consumer"
	ruleCross     = "service khác chỉ được dùng qua contracts"
	ruleBFF       = "bff chỉ dùng contracts của service và không dùng pgx"
	rulePure      = "pkg thuần chỉ dùng stdlib và pkg thuần"
	rulePkg       = "pkg không phụ thuộc services, bff, templates"
)

// violation dựng dòng vi phạm mong đợi của gói from khi import to.
func violation(from, to, rule string) string {
	return from + ": không được import " + to + " (" + rule + ")"
}

// each trả dòng vi phạm của from cho từng gói trong to.
func each(from, rule string, to ...string) []string {
	var lines []string
	for _, t := range to {
		lines = append(lines, violation(from, t, rule))
	}
	slices.Sort(lines)
	return lines
}

func TestCheck(t *testing.T) {
	appBanned := []string{
		demo + "/internal/store", demo + "/internal/store/db", demo + "/internal/api",
		demo + "/internal/consumer", demo + "/internal/integrations",
		"github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool",
		"minibox/pkg/httpx", "minibox/pkg/authn", "minibox/pkg/idempotency",
		"minibox/pkg/outbox", "minibox/pkg/inbox", "minibox/pkg/rabbitmq", "minibox/pkg/migrate",
	}
	entryBanned := []string{tmpl + "/internal/store", tmpl + "/internal/integrations/mail", "github.com/jackc/pgx/v5"}
	adapterBanned := []string{demo + "/internal/api/gen", demo + "/internal/consumer"}
	pure := []string{"errors", "uuid", "vendor/golang.org/x/net/idna", "minibox/pkg/apperr", "minibox/pkg/money", "minibox/pkg/quantity"}

	tests := []struct {
		name string
		pkg  Package
		want []string
	}{
		{
			name: "domain xét phụ thuộc bắc cầu",
			pkg: Package{
				ImportPath: demo + "/internal/domain",
				Deps:       []string{"errors", "github.com/google/uuid", "minibox/pkg/audit", demo + "/internal/app"},
			},
			want: each(demo+"/internal/domain", ruleDomain, "github.com/google/uuid", "minibox/pkg/audit", demo+"/internal/app"),
		},
		{
			name: "domain dùng stdlib, pkg thuần và domain con của mình",
			pkg: Package{
				ImportPath: tmpl + "/internal/domain",
				Deps:       append(slices.Clone(pure), tmpl+"/internal/domain/money"),
			},
		},
		{
			name: "contracts xét phụ thuộc bắc cầu",
			pkg:  Package{ImportPath: tmpl + "/contracts", Deps: []string{"time", "minibox/pkg/apperr"}},
			want: each(tmpl+"/contracts", ruleContracts, "minibox/pkg/apperr"),
		},
		{
			name: "contracts chỉ dùng stdlib",
			pkg:  Package{ImportPath: demo + "/contracts", Deps: []string{"encoding/json", "time"}},
		},
		{
			name: "app dùng adapter và hạ tầng",
			pkg:  Package{ImportPath: demo + "/internal/app/command", Imports: appBanned},
			want: each(demo+"/internal/app/command", ruleApp, appBanned...),
		},
		{
			name: "app dùng domain, pkg khác và không xét Deps",
			pkg: Package{
				ImportPath: demo + "/internal/app",
				Imports:    []string{"context", demo + "/internal/domain", "minibox/pkg/audit", "minibox/pkg/uow"},
				Deps:       []string{"github.com/jackc/pgx/v5"},
			},
		},
		{
			name: "api dùng store",
			pkg:  Package{ImportPath: tmpl + "/internal/api", Imports: entryBanned},
			want: each(tmpl+"/internal/api", ruleEntry, entryBanned...),
		},
		{
			name: "consumer dùng store",
			pkg:  Package{ImportPath: tmpl + "/internal/consumer/account", Imports: entryBanned},
			want: each(tmpl+"/internal/consumer/account", ruleEntry, entryBanned...),
		},
		{
			name: "api dùng app và hạ tầng HTTP",
			pkg: Package{
				ImportPath: demo + "/internal/api",
				Imports:    []string{demo + "/internal/app", "minibox/pkg/httpx"},
			},
		},
		{
			name: "consumer dùng app",
			pkg:  Package{ImportPath: demo + "/internal/consumer", Imports: []string{demo + "/internal/app"}},
		},
		{
			name: "store dùng api",
			pkg:  Package{ImportPath: demo + "/internal/store/db", Imports: adapterBanned},
			want: each(demo+"/internal/store/db", ruleAdapter, adapterBanned...),
		},
		{
			name: "integrations dùng api",
			pkg:  Package{ImportPath: demo + "/internal/integrations/mail", Imports: adapterBanned},
			want: each(demo+"/internal/integrations/mail", ruleAdapter, adapterBanned...),
		},
		{
			name: "store dùng app và pgx",
			pkg: Package{
				ImportPath: demo + "/internal/store",
				Imports:    []string{demo + "/internal/app", "github.com/jackc/pgx/v5"},
			},
		},
		{
			name: "integrations dùng app",
			pkg:  Package{ImportPath: demo + "/internal/integrations", Imports: []string{demo + "/internal/app"}},
		},
		{
			name: "import ruột của service khác",
			pkg: Package{
				ImportPath: demo + "/cmd/demo",
				Imports:    []string{"minibox/services/identity/internal/app", "minibox/services/identity/database", tmpl + "/internal/domain"},
			},
			want: each(demo+"/cmd/demo", ruleCross, "minibox/services/identity/internal/app", "minibox/services/identity/database", tmpl+"/internal/domain"),
		},
		{
			name: "service mẫu import ruột của service khác",
			pkg:  Package{ImportPath: tmpl + "/database", Imports: []string{"minibox/services/identity/database"}},
			want: each(tmpl+"/database", ruleCross, "minibox/services/identity/database"),
		},
		{
			name: "import contracts của service khác và gói của mình",
			pkg: Package{
				ImportPath: tmpl + "/cmd/service",
				Imports:    []string{"minibox/services/identity/contracts", tmpl + "/internal/store", tmpl + "/database"},
			},
		},
		{
			name: "thư mục services ngoài module không phải service",
			pkg:  Package{ImportPath: demo + "/internal/app", Imports: []string{"example.com/services/foo/internal/x"}},
		},
		{
			name: "templates/service ngoài module không phải service mẫu",
			pkg:  Package{ImportPath: demo + "/internal/app", Imports: []string{"example.com/templates/service/internal/x"}},
		},
		{
			name: "bff import ruột và database của service",
			pkg:  Package{ImportPath: "minibox/bff/admin/internal/api", Imports: []string{"minibox/services/identity/internal/app", "minibox/services/identity/database"}},
			want: each("minibox/bff/admin/internal/api", ruleBFF, "minibox/services/identity/internal/app", "minibox/services/identity/database"),
		},
		{
			name: "bff import pgx",
			pkg:  Package{ImportPath: "minibox/bff/admin/internal/session", Imports: []string{"github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool"}},
			want: each("minibox/bff/admin/internal/session", ruleBFF, "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool"),
		},
		{
			name: "bff import contracts, pkg và gói của mình",
			pkg: Package{
				ImportPath: "minibox/bff/admin/internal/api",
				Imports:    []string{"minibox/services/identity/contracts", "minibox/pkg/apperr", "minibox/bff/admin/internal/session"},
			},
		},
		{
			name: "pkg thuần import gói ngoài",
			pkg:  Package{ImportPath: "minibox/pkg/apperr", Imports: []string{"errors", "github.com/jackc/pgx/v5", "minibox/pkg/audit"}},
			want: each("minibox/pkg/apperr", rulePure, "github.com/jackc/pgx/v5", "minibox/pkg/audit"),
		},
		{
			name: "pkg thuần xét phụ thuộc bắc cầu",
			pkg:  Package{ImportPath: "minibox/pkg/currentuser", Deps: []string{"context", "uuid", "github.com/google/uuid"}},
			want: each("minibox/pkg/currentuser", rulePure, "github.com/google/uuid"),
		},
		{
			name: "pkg thuần dùng stdlib và ba gói thuần",
			pkg: Package{
				ImportPath: "minibox/pkg/authz",
				Imports:    []string{"context", "minibox/pkg/apperr", "minibox/pkg/currentuser"},
				Deps:       []string{"context", "time", "minibox/pkg/apperr", "minibox/pkg/currentuser"},
			},
		},
		{
			name: "pkg import services, bff và templates",
			pkg: Package{
				ImportPath: "minibox/pkg/audit",
				Imports:    []string{"minibox/services/identity/internal/app", "minibox/bff/admin/internal/api", "minibox/templates/service/internal/domain"},
			},
			want: each("minibox/pkg/audit", rulePkg, "minibox/services/identity/internal/app", "minibox/bff/admin/internal/api", "minibox/templates/service/internal/domain"),
		},
		{
			name: "pkg dùng pkg khác và stdlib",
			pkg:  Package{ImportPath: "minibox/pkg/httpx", Imports: []string{"context", "minibox/pkg/apperr"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Check([]Package{tt.pkg}); !slices.Equal(got, tt.want) {
				t.Errorf("Check() = %q, muốn %q", got, tt.want)
			}
		})
	}
}

func TestCheckLayout(t *testing.T) {
	inside := []string{
		"/cmd/demo", "/contracts", "/database", "/internal/domain", "/internal/app/query",
		"/internal/store/db", "/internal/api/gen", "/internal/consumer", "/internal/integrations/mail",
	}
	outside := []string{
		"", "/cmd", "/cmd/demo/sub", "/contracts/sub", "/database/sub", "/internal", "/internal/util", "/pkg",
	}
	for _, root := range []string{demo, tmpl} {
		for _, rel := range inside {
			if got := Check([]Package{{ImportPath: root + rel}}); len(got) != 0 {
				t.Errorf("Check(%s) = %q, muốn rỗng", root+rel, got)
			}
		}
		for _, rel := range outside {
			want := []string{root + rel + ": ngoài bố cục service"}
			if got := Check([]Package{{ImportPath: root + rel}}); !slices.Equal(got, want) {
				t.Errorf("Check(%s) = %q, muốn %q", root+rel, got, want)
			}
		}
	}
}

func TestCheckLayoutRepository(t *testing.T) {
	tests := []struct {
		name string
		pkg  string
		want []string
	}{
		{name: "gói services hợp lệ", pkg: demo + "/internal/domain"},
		{name: "gói templates hợp lệ", pkg: "minibox/templates/service/internal/domain"},
		{name: "gói bff hợp lệ", pkg: "minibox/bff/admin/internal/api"},
		{name: "gói pkg hợp lệ", pkg: "minibox/pkg/apperr"},
		{name: "gói internal hợp lệ", pkg: "minibox/internal/pgtest"},
		{name: "gói tools hợp lệ", pkg: "minibox/tools/archtest"},
		{
			name: "thư mục cấp một lạ",
			pkg:  "minibox/other/foo",
			want: []string{"minibox/other/foo: ngoài bố cục"},
		},
		{
			name: "gói gốc module",
			pkg:  "minibox",
			want: []string{"minibox: ngoài bố cục"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Check([]Package{{ImportPath: tt.pkg}}); !slices.Equal(got, tt.want) {
				t.Errorf("Check() = %q, muốn %q", got, tt.want)
			}
		})
	}
}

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

func TestCheckSortsViolations(t *testing.T) {
	got := Check([]Package{
		{ImportPath: tmpl + "/internal/util"},
		{ImportPath: demo + "/internal/store", Imports: []string{demo + "/internal/consumer", demo + "/internal/api"}},
	})
	want := []string{
		violation(demo+"/internal/store", demo+"/internal/api", ruleAdapter),
		violation(demo+"/internal/store", demo+"/internal/consumer", ruleAdapter),
		tmpl + "/internal/util: ngoài bố cục service",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Check() = %q, muốn %q", got, want)
	}
}
