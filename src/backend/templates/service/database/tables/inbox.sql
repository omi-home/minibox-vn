CREATE TABLE inbox (
    id         uuid        NOT NULL,
    event_name text        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_inbox PRIMARY KEY (id)
);

CREATE INDEX ix_inbox_created_at ON inbox (created_at);

COMMENT ON TABLE inbox IS 'Message id đã xử lý, để khử trùng phía nhận sự kiện.';
COMMENT ON COLUMN inbox.id IS 'not a foreign key: message id của broker, không tham chiếu một bảng nào.';
COMMENT ON COLUMN inbox.event_name IS 'Tên sự kiện đã nhận, ví dụ identity.AccountRegistered.v1.';
COMMENT ON COLUMN inbox.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN inbox.updated_at IS 'Thời điểm sửa gần nhất.';
