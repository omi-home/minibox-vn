CREATE TABLE recovery_code (
    id         uuid        NOT NULL,
    account_id uuid        NOT NULL,
    code_hash  text        NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_recovery_code PRIMARY KEY (id),
    CONSTRAINT uq_recovery_code_account_id_code_hash UNIQUE (account_id, code_hash),
    CONSTRAINT fk_recovery_code_account FOREIGN KEY (account_id) REFERENCES account (id)
);

COMMENT ON TABLE recovery_code IS 'Mã khôi phục MFA dùng một lần; chỉ lưu băm của mã.';
COMMENT ON COLUMN recovery_code.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN recovery_code.account_id IS 'Tài khoản sở hữu mã.';
COMMENT ON COLUMN recovery_code.code_hash IS 'Băm của mã, duy nhất trong một tài khoản.';
COMMENT ON COLUMN recovery_code.used_at IS 'Thời điểm mã được dùng; null khi chưa dùng.';
COMMENT ON COLUMN recovery_code.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN recovery_code.updated_at IS 'Thời điểm sửa gần nhất.';
