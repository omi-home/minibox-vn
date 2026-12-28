CREATE TABLE sample_item (
    id         uuid        NOT NULL,
    name       text        NOT NULL,
    version    integer     NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_sample_item PRIMARY KEY (id),
    CONSTRAINT ck_sample_item_name CHECK (char_length(name) BETWEEN 1 AND 100)
);

COMMENT ON TABLE sample_item IS 'Mặt hàng mẫu của service mẫu.';
COMMENT ON COLUMN sample_item.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN sample_item.name IS 'Tên mặt hàng mẫu, từ 1 đến 100 ký tự.';
COMMENT ON COLUMN sample_item.version IS 'Số phiên bản để khóa lạc quan, bắt đầu từ 1.';
COMMENT ON COLUMN sample_item.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN sample_item.updated_at IS 'Thời điểm sửa gần nhất.';
