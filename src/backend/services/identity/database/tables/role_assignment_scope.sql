CREATE TABLE role_assignment_scope (
    id                 uuid        NOT NULL,
    role_assignment_id uuid        NOT NULL,
    kind               text        NOT NULL,
    code               text        NOT NULL,
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL,
    CONSTRAINT pk_role_assignment_scope PRIMARY KEY (id),
    CONSTRAINT uq_role_assignment_scope_role_assignment_id_kind_code UNIQUE (role_assignment_id, kind, code),
    CONSTRAINT fk_role_assignment_scope_role_assignment FOREIGN KEY (role_assignment_id) REFERENCES role_assignment (id) ON DELETE CASCADE,
    CONSTRAINT ck_role_assignment_scope_kind CHECK (kind IN ('farm', 'warehouse'))
);

COMMENT ON TABLE role_assignment_scope IS 'Phạm vi farm hoặc kho của một phân công; không có dòng nghĩa là toàn hệ thống.';
COMMENT ON COLUMN role_assignment_scope.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN role_assignment_scope.role_assignment_id IS 'Phân công sở hữu phạm vi.';
COMMENT ON COLUMN role_assignment_scope.kind IS 'Loại phạm vi: farm hoặc warehouse.';
COMMENT ON COLUMN role_assignment_scope.code IS 'Mã trang trại hoặc kho.';
COMMENT ON COLUMN role_assignment_scope.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN role_assignment_scope.updated_at IS 'Thời điểm sửa gần nhất.';
