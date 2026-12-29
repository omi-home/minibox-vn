CREATE TABLE idempotency_key (
    id            uuid        NOT NULL,
    account_id    uuid        NOT NULL,
    request_key   uuid        NOT NULL,
    request_hash  bytea       NOT NULL,
    response_body jsonb,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    CONSTRAINT pk_idempotency_key PRIMARY KEY (id),
    CONSTRAINT uq_idempotency_key_account_id_request_key UNIQUE (account_id, request_key),
    CONSTRAINT fk_idempotency_key_account FOREIGN KEY (account_id) REFERENCES account (id)
);

CREATE INDEX ix_idempotency_key_created_at ON idempotency_key (created_at);

COMMENT ON TABLE idempotency_key IS 'Khóa chống trùng của các thao tác ghi, riêng theo từng tài khoản.';
COMMENT ON COLUMN idempotency_key.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN idempotency_key.account_id IS 'Tài khoản gửi yêu cầu.';
COMMENT ON COLUMN idempotency_key.request_key IS 'Giá trị Idempotency-Key của yêu cầu, duy nhất trong một tài khoản.';
COMMENT ON COLUMN idempotency_key.request_hash IS 'Băm của nội dung gửi lên, để nhận ra khóa bị dùng lại cho nội dung khác.';
COMMENT ON COLUMN idempotency_key.response_body IS 'Nội dung trả về của lần đầu; null khi không lưu nội dung.';
COMMENT ON COLUMN idempotency_key.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN idempotency_key.updated_at IS 'Thời điểm sửa gần nhất.';
