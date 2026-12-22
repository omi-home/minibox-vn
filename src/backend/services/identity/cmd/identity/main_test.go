package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"minibox/internal/pgtest"
	"minibox/pkg/migrate"
	"minibox/services/identity/database"
)

const adminOrigin = "https://admin.minibox.test"

var linkRE = regexp.MustCompile(`^` + regexp.QuoteMeta(adminOrigin) + `/activate#token=[A-Za-z0-9_-]+\n$`)

// newDB dựng DB thật đã migrate và đặt biến cấu hình cho --create-owner.
func newDB(t *testing.T) {
	t.Helper()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(context.Background(), db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", db.AppURL("identity"))
	t.Setenv("ADMIN_ORIGIN", adminOrigin)
}

func exec(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(context.Background(), args, &o, &e)
	return code, o.String(), e.String()
}

func TestCreateOwnerPrintsOneLink(t *testing.T) {
	newDB(t)
	code, out, errOut := exec("--create-owner", "--email", "chu@minibox.vn", "--name", "Chủ shop")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut)
	}
	if !linkRE.MatchString(out) {
		t.Errorf("stdout = %q, muốn đúng một dòng link kích hoạt", out)
	}
	tok := out[strings.Index(out, "=")+1 : len(out)-1]
	if strings.Contains(errOut, tok) {
		t.Errorf("stderr chứa token: %q", errOut)
	}
}

func TestCreateOwnerDefaultName(t *testing.T) {
	newDB(t)
	if code, _, errOut := exec("--create-owner", "--email", "chu.shop@minibox.vn"); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut)
	}
	pool := openPool(t)
	var name string
	if err := pool.QueryRow(context.Background(), "select display_name from identity.account").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "chu.shop" {
		t.Errorf("display_name = %q, muốn %q", name, "chu.shop")
	}
}

func TestCreateOwnerAfterActivationFails(t *testing.T) {
	newDB(t)
	if code, _, errOut := exec("--create-owner", "--email", "chu@minibox.vn"); code != 0 {
		t.Fatalf("lần đầu: code = %d, stderr = %q", code, errOut)
	}
	pool := openPool(t)
	if _, err := pool.Exec(context.Background(), "update identity.account set status = 'active'"); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := exec("--create-owner", "--email", "chu@minibox.vn")
	if code != 1 {
		t.Errorf("code = %d, muốn 1", code)
	}
	if out != "" {
		t.Errorf("stdout = %q, muốn rỗng", out)
	}
	if !strings.Contains(errOut, "đã tồn tại") {
		t.Errorf("stderr = %q, muốn nêu lý do", errOut)
	}
}

func TestMissingConfigNamesVariables(t *testing.T) {
	for _, k := range []string{"DATABASE_URL", "ADMIN_ORIGIN", "JWT_ISSUER", "JWT_SIGNING_KEY"} {
		t.Setenv(k, "")
	}
	code, _, errOut := exec("--create-owner", "--email", "chu@minibox.vn")
	if code != 1 || !strings.Contains(errOut, "DATABASE_URL") || !strings.Contains(errOut, "ADMIN_ORIGIN") {
		t.Errorf("create-owner: code = %d, stderr = %q", code, errOut)
	}
	code, _, errOut = exec()
	if code != 1 {
		t.Errorf("server: code = %d, muốn 1", code)
	}
	for _, k := range []string{"DATABASE_URL", "JWT_ISSUER", "JWT_SIGNING_KEY"} {
		if !strings.Contains(errOut, k) {
			t.Errorf("server: stderr = %q, thiếu %s", errOut, k)
		}
	}
}

func TestMigrateDoesNotNeedDatabaseURL(t *testing.T) {
	db := pgtest.New(t)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("MINIBOX_MIGRATOR_CONNECTION", db.MigratorURL("identity"))
	code, _, errOut := exec("--migrate")
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut)
	}
	if strings.Contains(errOut, "DATABASE_URL") {
		t.Errorf("stderr nhắc DATABASE_URL: %q", errOut)
	}
}

func openPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
