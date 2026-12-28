// Package idempotency chạy một thao tác ghi đúng một lần cho mỗi khóa chống
// trùng của một tài khoản, dựa trên bảng idempotency_key của service.
package idempotency

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"minibox/pkg/apperr"
	"minibox/pkg/uow"

	"uuid"
)

var (
	// ErrReused báo khóa đã được dùng cho một yêu cầu có Hash khác.
	ErrReused = apperr.New(apperr.Conflict, "idempotency_key_reused",
		"Khóa chống trùng đã được dùng cho một yêu cầu khác.")
	// ErrInProgress báo lần gửi đầu của khóa vẫn đang chạy khi hết hạn chờ.
	ErrInProgress = apperr.New(apperr.Conflict, "idempotency_in_progress",
		"Yêu cầu cùng khóa chống trùng đang được xử lý.")
	// ErrWithheld báo thao tác đã xong nhưng kết quả của lần đầu không được lưu.
	ErrWithheld = apperr.New(apperr.Conflict, "idempotency_result_withheld",
		"Thao tác đã được thực hiện; kết quả của lần đầu không được trả lại.")
)

const (
	// set_config nhận tham số, còn SET LOCAL thì không; hai cách tương đương.
	setLockTimeout = `SELECT set_config('lock_timeout', $1, true)`

	// claimKey trả id khi khóa mới hoặc đã quá hạn, không trả dòng nào khi là
	// gửi trùng. Dòng của transaction khác chưa xong thì câu này chờ nó. Khi là
	// gửi trùng, dòng cũ vẫn bị khóa tới hết transaction.
	claimKey = `INSERT INTO idempotency_key
		(id, account_id, request_key, request_hash, created_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())
		ON CONFLICT (account_id, request_key) DO UPDATE
		SET request_hash = excluded.request_hash, created_at = now(), updated_at = now()
		WHERE idempotency_key.created_at < now() - interval '24 hours'
		RETURNING id`

	resetLockTimeout = `SET LOCAL lock_timeout = 0`

	// saveBody luôn chạy, kể cả với body null, để xóa body của khóa quá hạn.
	saveBody = `UPDATE idempotency_key SET response_body = $2 WHERE id = $1`

	readKey = `SELECT request_hash, response_body FROM idempotency_key
		WHERE account_id = $1 AND request_key = $2`
)

// lockNotAvailable là SQLSTATE khi hết lock_timeout.
const lockNotAvailable = "55P03"

// Request nhận dạng một yêu cầu ghi.
type Request struct {
	// AccountID là tài khoản gửi yêu cầu; Key là khóa chống trùng, tính riêng cho từng tài khoản.
	AccountID, Key uuid.UUID
	// Hash là băm của thao tác và nội dung gửi lên.
	Hash [32]byte
	// Withhold là không lưu body của lần đầu; lần gửi trùng nhận ErrWithheld.
	Withhold bool
}

// Store giữ khóa chống trùng trong cùng transaction với nghiệp vụ.
type Store struct {
	tx       *uow.UnitOfWork
	lockWait time.Duration
}

// New tạo Store chạy transaction bằng tx.
func New(tx *uow.UnitOfWork) *Store {
	return &Store{tx: tx, lockWait: 5 * time.Second}
}

// Do chạy fn đúng một lần cho mỗi (AccountID, Key) trong 24 giờ. Khóa và mọi
// thứ fn ghi qua uow.Tx nằm trong một transaction, nên fn lỗi thì gửi lại sẽ
// chạy lại từ đầu. Lần đầu trả body của fn (JSON, hoặc nil khi không có); lần
// gửi trùng không chạy fn mà trả body đã lưu với replayed = true. Lần đầu còn
// đang chạy thì chờ tối đa 5 giây rồi trả ErrInProgress. Khác Hash trả
// ErrReused; Withhold trả ErrWithheld.
func (s *Store) Do(ctx context.Context, r Request, fn func(ctx context.Context) (body []byte, err error)) (body []byte, replayed bool, err error) {
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		id, claimed, err := s.claim(ctx, r)
		if err != nil {
			return err
		}
		if !claimed {
			replayed = true
			body, err = replay(ctx, r)
			return err
		}
		if body, err = fn(ctx); err != nil {
			return err
		}
		return save(ctx, id, r, body)
	})
	if err != nil {
		return nil, false, err
	}
	return body, replayed, nil
}

// claim giữ khóa cho r; claimed = false khi khóa đã có và còn hạn.
func (s *Store) claim(ctx context.Context, r Request) (id uuid.UUID, claimed bool, err error) {
	tx := uow.Tx(ctx)
	if _, err := tx.Exec(ctx, setLockTimeout, strconv.FormatInt(s.lockWait.Milliseconds(), 10)); err != nil {
		return id, false, fmt.Errorf("idempotency: đặt hạn chờ khóa: %w", err)
	}
	err = tx.QueryRow(ctx, claimKey, uuid.NewV7(), r.AccountID, r.Key, r.Hash[:]).Scan(&id)
	claimed = err == nil
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable:
		return id, false, ErrInProgress
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return id, false, fmt.Errorf("idempotency: giữ khóa: %w", err)
	}
	if _, err := tx.Exec(ctx, resetLockTimeout); err != nil {
		return id, false, fmt.Errorf("idempotency: bỏ hạn chờ khóa: %w", err)
	}
	return id, claimed, nil
}

// save lưu body của lần đầu, hoặc null khi r.Withhold.
func save(ctx context.Context, id uuid.UUID, r Request, body []byte) error {
	if r.Withhold {
		body = nil
	}
	if _, err := uow.Tx(ctx).Exec(ctx, saveBody, id, body); err != nil {
		return fmt.Errorf("idempotency: lưu kết quả: %w", err)
	}
	return nil
}

// replay trả body đã lưu của lần đầu.
func replay(ctx context.Context, r Request) ([]byte, error) {
	var hash, body []byte
	if err := uow.Tx(ctx).QueryRow(ctx, readKey, r.AccountID, r.Key).Scan(&hash, &body); err != nil {
		return nil, fmt.Errorf("idempotency: đọc khóa: %w", err)
	}
	if !bytes.Equal(hash, r.Hash[:]) {
		return nil, ErrReused
	}
	if r.Withhold {
		return nil, ErrWithheld
	}
	return body, nil
}
