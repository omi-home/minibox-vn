CREATE TABLE outbox (
    id              uuid        NOT NULL,
    event_name      text        NOT NULL,
    body            jsonb       NOT NULL,
    traceparent     text        NOT NULL,
    attempt_count   integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    sent_at         timestamptz,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    CONSTRAINT pk_outbox PRIMARY KEY (id),
    CONSTRAINT ck_outbox_attempt_count CHECK (attempt_count >= 0)
);

CREATE INDEX ix_outbox_id_unsent ON outbox (id) WHERE sent_at IS NULL;
CREATE INDEX ix_outbox_sent_at ON outbox (sent_at) WHERE sent_at IS NOT NULL;

COMMENT ON TABLE outbox IS 'Sự kiện chờ phát, ghi trong cùng transaction với dữ liệu tạo ra nó.';
COMMENT ON COLUMN outbox.id IS 'Khóa chính UUIDv7 do Go sinh, cũng là message id gửi sang broker.';
COMMENT ON COLUMN outbox.event_name IS 'Tên sự kiện, ví dụ sample.SampleItemCreated.v1.';
COMMENT ON COLUMN outbox.body IS 'Nội dung sự kiện dạng JSON.';
COMMENT ON COLUMN outbox.traceparent IS 'Trace của request tạo ra sự kiện, để log của broker và phía nhận nối lại được.';
COMMENT ON COLUMN outbox.attempt_count IS 'Số lần gửi thất bại, không âm.';
COMMENT ON COLUMN outbox.next_attempt_at IS 'Thời điểm đến hạn thử gửi.';
COMMENT ON COLUMN outbox.sent_at IS 'Thời điểm broker xác nhận đã nhận; null khi chưa gửi.';
COMMENT ON COLUMN outbox.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN outbox.updated_at IS 'Thời điểm sửa gần nhất.';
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
