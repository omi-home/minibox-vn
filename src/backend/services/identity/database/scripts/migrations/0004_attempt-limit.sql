CREATE TABLE attempt_limit (
    id             uuid        NOT NULL,
    subject        text        NOT NULL,
    failure_count  integer     NOT NULL,
    last_failed_at timestamptz NOT NULL,
    locked_until   timestamptz,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    CONSTRAINT pk_attempt_limit PRIMARY KEY (id),
    CONSTRAINT uq_attempt_limit_subject UNIQUE (subject),
    CONSTRAINT ck_attempt_limit_failure_count CHECK (failure_count >= 0)
);

CREATE INDEX ix_attempt_limit_last_failed_at ON attempt_limit (last_failed_at);

COMMENT ON TABLE attempt_limit IS 'Bộ đếm lần thử sai theo đối tượng, để khóa tạm khi sai quá nhiều lần.';
COMMENT ON COLUMN attempt_limit.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN attempt_limit.subject IS 'Đối tượng đếm, duy nhất; không bao giờ chứa email hay IP dạng gốc.';
COMMENT ON COLUMN attempt_limit.failure_count IS 'Số lần thử sai liên tiếp, không âm.';
COMMENT ON COLUMN attempt_limit.last_failed_at IS 'Thời điểm lần thử sai gần nhất.';
COMMENT ON COLUMN attempt_limit.locked_until IS 'Thời điểm hết khóa tạm; null khi không khóa.';
COMMENT ON COLUMN attempt_limit.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN attempt_limit.updated_at IS 'Thời điểm sửa gần nhất.';
