CREATE TABLE activation_token (
    id         uuid        NOT NULL,
    account_id uuid        NOT NULL,
    token_hash text        NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_activation_token PRIMARY KEY (id),
    CONSTRAINT uq_activation_token_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_activation_token_account FOREIGN KEY (account_id) REFERENCES account (id)
);

CREATE INDEX ix_activation_token_account_id ON activation_token (account_id);

COMMENT ON TABLE activation_token IS 'Token kích hoạt tài khoản dùng một lần; chỉ lưu SHA-256 của token.';
COMMENT ON COLUMN activation_token.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN activation_token.account_id IS 'Tài khoản được kích hoạt.';
COMMENT ON COLUMN activation_token.token_hash IS 'SHA-256 của token, duy nhất.';
COMMENT ON COLUMN activation_token.expires_at IS 'Thời điểm token hết hạn.';
COMMENT ON COLUMN activation_token.used_at IS 'Thời điểm token được dùng; null khi chưa dùng.';
COMMENT ON COLUMN activation_token.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN activation_token.updated_at IS 'Thời điểm sửa gần nhất.';
