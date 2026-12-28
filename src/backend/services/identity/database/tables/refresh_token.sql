CREATE TABLE refresh_token (
    id         uuid        NOT NULL,
    session_id uuid        NOT NULL,
    token_hash text        NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_refresh_token PRIMARY KEY (id),
    CONSTRAINT uq_refresh_token_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_refresh_token_session FOREIGN KEY (session_id) REFERENCES refresh_session (id)
);

CREATE INDEX ix_refresh_token_session_id ON refresh_token (session_id);

COMMENT ON TABLE refresh_token IS 'Refresh token dùng một lần; chỉ lưu SHA-256 của token.';
COMMENT ON COLUMN refresh_token.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN refresh_token.session_id IS 'Phiên chứa token.';
COMMENT ON COLUMN refresh_token.token_hash IS 'SHA-256 của token, duy nhất.';
COMMENT ON COLUMN refresh_token.used_at IS 'Thời điểm token được đổi lấy token mới; null khi chưa dùng.';
COMMENT ON COLUMN refresh_token.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN refresh_token.updated_at IS 'Thời điểm sửa gần nhất.';
