package archtest

import (
	"strings"
	"testing"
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

func TestParseFails(t *testing.T) {
	if _, err := parse(strings.NewReader(`{"ImportPath":"minibox/pkg/apperr"`)); err == nil {
		t.Error("parse(JSON bị cắt dở) = nil lỗi, muốn lỗi")
	}
}
