CREATE TABLE role (
    id          uuid        NOT NULL,
    code        text        NOT NULL,
    name        text        NOT NULL,
    description text        NOT NULL,
    limitation  text        NOT NULL,
    position    integer     NOT NULL,
    version     integer     NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CONSTRAINT pk_role PRIMARY KEY (id),
    CONSTRAINT uq_role_code UNIQUE (code)
);

COMMENT ON TABLE role IS 'Vai trò nhân viên với tập quyền của nó.';
COMMENT ON COLUMN role.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN role.code IS 'Mã vai trò, duy nhất.';
COMMENT ON COLUMN role.name IS 'Tên hiển thị của vai trò.';
COMMENT ON COLUMN role.description IS 'Mô tả công việc của vai trò.';
COMMENT ON COLUMN role.limitation IS 'Giới hạn của vai trò.';
COMMENT ON COLUMN role.position IS 'Vị trí sắp xếp khi liệt kê.';
COMMENT ON COLUMN role.version IS 'Số phiên bản để khóa lạc quan, bắt đầu từ 1.';
COMMENT ON COLUMN role.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN role.updated_at IS 'Thời điểm sửa gần nhất.';
