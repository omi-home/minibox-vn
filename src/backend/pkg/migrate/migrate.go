// Package migrate áp script SQL của một service vào schema của nó và ghi
// journal có checksum vào <schema>.schema_version.
//
// Thư mục scripts gồm migrations/ (áp một lần, ghi journal), pre-deployment/
// và post-deployment/ (chạy mỗi lần, trước và sau migrations, không ghi
// journal). Script được áp theo thứ tự tên file .sql trong từng thư mục.
package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ConnectionEnv là biến môi trường chứa chuỗi kết nối role migrator cho RunIfRequested.
const ConnectionEnv = "MINIBOX_MIGRATOR_CONNECTION"

type script struct {
	name     string
	sql      string
	checksum string
}

// Run áp các script vào schema qua connString và trả tên các migration vừa áp.
// Mọi checksum trong journal được kiểm trước khi áp bất cứ script nào; script
// đã áp mà bị sửa (không tính đổi CRLF thành LF) làm Run dừng với lỗi nêu tên
// script. Mỗi script chạy trong một transaction; Run giữ advisory lock theo
// schema nên nhiều Run song song không áp trùng.
func Run(ctx context.Context, connString, schema string, scripts fs.FS) (applied []string, err error) {
	pre, err := load(scripts, "pre-deployment")
	if err != nil {
		return nil, err
	}
	migrations, err := load(scripts, "migrations")
	if err != nil {
		return nil, err
	}
	post, err := load(scripts, "post-deployment")
	if err != nil {
		return nil, err
	}

	cfg, err := pgx.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("migrate: chuỗi kết nối: %w", err)
	}
	ident := pgx.Identifier{schema}.Sanitize()
	cfg.RuntimeParams["search_path"] = ident
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("migrate: kết nối: %w", err)
	}
	// Đóng kết nối cũng nhả advisory lock của phiên.
	defer conn.Close(context.WithoutCancel(ctx))

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, "minibox.migrate."+schema); err != nil {
		return nil, fmt.Errorf("migrate: lấy khóa: %w", err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS `+ident+`.schema_version (
		script text PRIMARY KEY,
		checksum text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, fmt.Errorf("migrate: tạo journal: %w", err)
	}
	// Default privileges cấp DML cho <schema>_app trên mọi bảng mới; journal
	// thì app không được đụng. Chạy cả khi bảng đã có để sửa journal cũ.
	if _, err := conn.Exec(ctx, `REVOKE ALL ON `+ident+`.schema_version FROM `+pgx.Identifier{schema + "_app"}.Sanitize()); err != nil {
		return nil, fmt.Errorf("migrate: thu hồi quyền journal: %w", err)
	}

	rows, err := conn.Query(ctx, `SELECT script, checksum FROM `+ident+`.schema_version`)
	if err != nil {
		return nil, fmt.Errorf("migrate: đọc journal: %w", err)
	}
	journal := map[string]string{}
	var name, sum string
	if _, err := pgx.ForEachRow(rows, []any{&name, &sum}, func() error {
		journal[name] = sum
		return nil
	}); err != nil {
		return nil, fmt.Errorf("migrate: đọc journal: %w", err)
	}

	var edited []string
	var pending []script
	for _, s := range migrations {
		sum, ok := journal[s.name]
		switch {
		case !ok:
			pending = append(pending, s)
		case sum != s.checksum:
			edited = append(edited, s.name)
		}
	}
	if len(edited) > 0 {
		return nil, fmt.Errorf("migrate: script đã áp bị sửa: %s", strings.Join(edited, ", "))
	}

	for _, s := range pre {
		if err := apply(ctx, conn, "pre-deployment/"+s.name, s.sql, ""); err != nil {
			return nil, err
		}
	}
	for _, s := range pending {
		insert := `INSERT INTO ` + ident + `.schema_version (script, checksum) VALUES ($1, $2)`
		if err := apply(ctx, conn, s.name, s.sql, insert, s.name, s.checksum); err != nil {
			return applied, err
		}
		applied = append(applied, s.name)
	}
	for _, s := range post {
		if err := apply(ctx, conn, "post-deployment/"+s.name, s.sql, ""); err != nil {
			return applied, err
		}
	}
	return applied, nil
}

// apply chạy sql và câu ghi journal (nếu có) trong cùng một transaction.
func apply(ctx context.Context, conn *pgx.Conn, name, sql, journal string, args ...any) error {
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
		if journal != "" {
			_, err := tx.Exec(ctx, journal, args...)
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("migrate: áp %s: %w", name, err)
	}
	return nil
}

// load đọc các file .sql trực tiếp trong dir theo thứ tự tên; dir không có thì rỗng.
func load(scripts fs.FS, dir string) ([]script, error) {
	entries, err := fs.ReadDir(scripts, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("migrate: đọc %s: %w", dir, err)
	}
	var out []script
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" {
			continue
		}
		raw, err := fs.ReadFile(scripts, path.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("migrate: đọc %s: %w", e.Name(), err)
		}
		sql := strings.ReplaceAll(string(raw), "\r\n", "\n")
		sum := sha256.Sum256([]byte(sql))
		out = append(out, script{name: e.Name(), sql: sql, checksum: hex.EncodeToString(sum[:])})
	}
	slices.SortFunc(out, func(a, b script) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// RunIfRequested chạy Run khi args có "--migrate", kết nối lấy từ
// MINIBOX_MIGRATOR_CONNECTION, và trả handled = true. Không có "--migrate"
// thì không làm gì và trả handled = false.
func RunIfRequested(ctx context.Context, args []string, schema string, scripts fs.FS) (handled bool, err error) {
	if !slices.Contains(args, "--migrate") {
		return false, nil
	}
	connString := os.Getenv(ConnectionEnv)
	if connString == "" {
		return true, fmt.Errorf("migrate: thiếu biến môi trường %s", ConnectionEnv)
	}
	applied, err := Run(ctx, connString, schema, scripts)
	for _, name := range applied {
		slog.InfoContext(ctx, "migrate: đã áp script", "schema", schema, "script", name)
	}
	return true, err
}
