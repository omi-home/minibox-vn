package pgtest

import (
	"strings"
	"testing"
	"testing/fstest"
)

const accountSQL = `CREATE TABLE account (id uuid PRIMARY KEY, email text NOT NULL);`

func TestStateDiffReportsMissingColumn(t *testing.T) {
	dir := fstest.MapFS{
		"scripts/migrations/0001_a.sql": {Data: []byte(accountSQL)},
		"tables/account.sql":            {Data: []byte(`CREATE TABLE account (id uuid PRIMARY KEY);`)},
	}
	diff := stateDiff(t, "identity", dir)
	if !strings.Contains(diff, "-     email text NOT NULL") {
		t.Fatalf("diff không nêu cột email thiếu ở trạng thái đích:\n%s", diff)
	}
}

func TestStateDiffEmptyWhenEqual(t *testing.T) {
	dir := fstest.MapFS{
		"scripts/migrations/0001_a.sql": {Data: []byte(accountSQL)},
		"tables/account.sql":            {Data: []byte(accountSQL)},
	}
	if diff := stateDiff(t, "identity", dir); diff != "" {
		t.Fatalf("hai bên giống nhau nhưng diff không rỗng:\n%s", diff)
	}
}
