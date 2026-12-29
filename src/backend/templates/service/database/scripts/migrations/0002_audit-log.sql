CREATE TABLE audit_log (
    id                uuid        NOT NULL,
    actor_account_id  uuid,
    actor_name        text,
    action            text        NOT NULL,
    target_kind       text        NOT NULL,
    target_id         uuid        NOT NULL,
    target_name       text        NOT NULL,
    before_values     text[]      NOT NULL DEFAULT '{}',
    after_values      text[]      NOT NULL DEFAULT '{}',
    trace_id          text,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    CONSTRAINT pk_audit_log PRIMARY KEY (id)
);

CREATE INDEX ix_audit_log_created_at_id ON audit_log (created_at DESC, id DESC);
CREATE INDEX ix_audit_log_actor_account_id ON audit_log (actor_account_id);
CREATE INDEX ix_audit_log_target_id ON audit_log (target_id);

-- Nhật ký chỉ ghi thêm: role app không được sửa hay xóa dòng đã ghi.
REVOKE UPDATE, DELETE ON audit_log FROM sample_app;

COMMENT ON TABLE audit_log IS 'Nhật ký thay đổi, chỉ ghi thêm; không sửa hay xóa dòng đã ghi.';
COMMENT ON COLUMN audit_log.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN audit_log.actor_account_id IS 'not a foreign key: tài khoản nằm ở schema khác (identity.account), nên không có khóa ngoại tới bảng đó; null khi không có người thực hiện.';
COMMENT ON COLUMN audit_log.actor_name IS 'Tên hiển thị của người thực hiện tại thời điểm ghi; null khi không có người thực hiện.';
COMMENT ON COLUMN audit_log.action IS 'Mã thao tác, ví dụ sample_item_created.';
COMMENT ON COLUMN audit_log.target_kind IS 'Loại của đối tượng bị tác động, ví dụ sample_item hoặc known_account.';
COMMENT ON COLUMN audit_log.target_id IS 'not a foreign key: đối tượng có thể nằm ở schema này hoặc schema khác tùy target_kind, nên không có khóa ngoại tới một bảng cố định.';
COMMENT ON COLUMN audit_log.target_name IS 'Tên hiển thị của đối tượng bị tác động tại thời điểm ghi.';
COMMENT ON COLUMN audit_log.before_values IS 'Các giá trị trước khi đổi, dạng text; mặc định mảng rỗng.';
COMMENT ON COLUMN audit_log.after_values IS 'Các giá trị sau khi đổi, dạng text; mặc định mảng rỗng.';
COMMENT ON COLUMN audit_log.trace_id IS 'not a foreign key: mã trace của request, không tham chiếu một bảng nào; null khi không có.';
COMMENT ON COLUMN audit_log.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN audit_log.updated_at IS 'Thời điểm sửa gần nhất.';
