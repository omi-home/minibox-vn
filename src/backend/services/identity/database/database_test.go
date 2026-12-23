package database_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/internal/pgtest"
	"minibox/pkg/migrate"
	"minibox/services/identity/database"
)

func TestStateMatchesMigrations(t *testing.T) {
	pgtest.AssertState(t, "identity", os.DirFS("."))
}

func TestCheckConstraints(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	conn, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	const insert = `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, $2, 'x', $3, now(), now())`
	cases := []struct {
		name, kind, status string
		ok                 bool
	}{
		{"hợp lệ", "staff", "pending", true},
		{"kind lạ", "admin", "active", false},
		{"status lạ", "customer", "banned", false},
	}
	for i, c := range cases {
		_, err := conn.Exec(ctx, insert, c.kind, string(rune('a'+i))+"@x.vn", c.status)
		var pgErr *pgconn.PgError
		switch {
		case c.ok && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case !c.ok && (!errors.As(err, &pgErr) || pgErr.Code != "23514"):
			t.Errorf("%s: cần SQLSTATE 23514, nhận %v", c.name, err)
		}
	}
}

func TestOneTOTPCredentialPerAccount(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	scripts, err := fs.Sub(database.Scripts, "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Run(ctx, db.MigratorURL("identity"), "identity", scripts); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	conn, err := pgx.Connect(ctx, db.AppURL("identity"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	var accountID string
	err = conn.QueryRow(ctx, `INSERT INTO identity.account
		(id, kind, email, email_normalized, display_name, status, created_at, updated_at)
		VALUES (gen_random_uuid(), 'staff', 'a@x.vn', 'a@x.vn', 'x', 'active', now(), now())
		RETURNING id::text`).Scan(&accountID)
	if err != nil {
		t.Fatal(err)
	}

	const insert = `INSERT INTO identity.totp_credential
		(id, account_id, secret_ciphertext, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, '\x00', now(), now())`
	if _, err := conn.Exec(ctx, insert, accountID); err != nil {
		t.Fatalf("thông tin TOTP đầu tiên: %v", err)
	}
	_, err = conn.Exec(ctx, insert, accountID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("thông tin TOTP thứ hai: cần SQLSTATE 23505, nhận %v", err)
	}
}
