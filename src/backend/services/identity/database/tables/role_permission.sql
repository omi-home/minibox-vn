CREATE TABLE role_permission (
    id              uuid        NOT NULL,
    role_id         uuid        NOT NULL,
    permission_code text        NOT NULL,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    CONSTRAINT pk_role_permission PRIMARY KEY (id),
    CONSTRAINT uq_role_permission_role_id_permission_code UNIQUE (role_id, permission_code),
    CONSTRAINT fk_role_permission_role FOREIGN KEY (role_id) REFERENCES role (id)
);

COMMENT ON TABLE role_permission IS 'Quyền của một vai trò.';
COMMENT ON COLUMN role_permission.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN role_permission.role_id IS 'Vai trò sở hữu quyền.';
COMMENT ON COLUMN role_permission.permission_code IS 'Mã quyền, duy nhất trong một vai trò.';
COMMENT ON COLUMN role_permission.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN role_permission.updated_at IS 'Thời điểm sửa gần nhất.';
