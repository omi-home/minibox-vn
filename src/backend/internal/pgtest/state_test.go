package pgtest

import (
	"strings"
	"testing"
	"testing/fstest"
)

const accountSQL = `CREATE TABLE account (id uuid PRIMARY KEY, email text NOT NULL);`

func mapFS(scripts, tables string) fstest.MapFS {
	return fstest.MapFS{
		"scripts/migrations/0001_a.sql": {Data: []byte(scripts)},
		"tables/account.sql":            {Data: []byte(tables)},
	}
}

func TestStateDiffReportsMissingColumn(t *testing.T) {
	diff, err := stateDiff(t, "identity", mapFS(accountSQL, `CREATE TABLE account (id uuid PRIMARY KEY);`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "-     email text NOT NULL") {
		t.Fatalf("diff không nêu cột email thiếu ở trạng thái đích:\n%s", diff)
	}
}

func TestStateDiffEmptyWhenEqual(t *testing.T) {
	diff, err := stateDiff(t, "identity", mapFS(accountSQL, accountSQL))
	if err != nil || diff != "" {
		t.Fatalf("hai bên giống nhau nhưng diff = %q, err = %v", diff, err)
	}
}

func TestStateDiffReportsColumnOrder(t *testing.T) {
	diff, err := stateDiff(t, "identity", mapFS(
		`CREATE TABLE account (id uuid, a text, b text, c text);`,
		`CREATE TABLE account (id uuid, b text, a text, c text);`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "khác thứ tự") {
		t.Fatalf("khác thứ tự cột phải bị báo, nhận %q", diff)
	}
}

func TestStateDiffRequiresMigrationsAndTables(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"thiếu migrations":     {"tables/account.sql": {Data: []byte(accountSQL)}},
		"migrations không sql": {"scripts/migrations/README.md": {Data: []byte("x")}, "tables/account.sql": {Data: []byte(accountSQL)}},
		"thiếu tables":         {"scripts/migrations/0001_a.sql": {Data: []byte(accountSQL)}},
		"tables không sql":     {"scripts/migrations/0001_a.sql": {Data: []byte(accountSQL)}, "tables/README.md": {Data: []byte("x")}},
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := stateDiff(t, "identity", dir); err == nil {
				t.Fatal("cần lỗi")
			}
		})
	}
}

func TestStateDiffAllowsMissingPrePost(t *testing.T) {
	if _, err := stateDiff(t, "identity", mapFS(accountSQL, accountSQL)); err != nil {
		t.Fatal(err)
	}
}
