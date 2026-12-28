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

CREATE TABLE role_assignment (
    id         uuid        NOT NULL,
    account_id uuid        NOT NULL,
    role_id    uuid        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_role_assignment PRIMARY KEY (id),
    CONSTRAINT uq_role_assignment_account_id_role_id UNIQUE (account_id, role_id),
    CONSTRAINT fk_role_assignment_account FOREIGN KEY (account_id) REFERENCES account (id),
    CONSTRAINT fk_role_assignment_role FOREIGN KEY (role_id) REFERENCES role (id)
);

CREATE INDEX ix_role_assignment_role_id ON role_assignment (role_id);

COMMENT ON TABLE role_assignment IS 'Phân công vai trò cho tài khoản, mỗi tài khoản tối đa một lần mỗi vai trò.';
COMMENT ON COLUMN role_assignment.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN role_assignment.account_id IS 'Tài khoản được giao vai trò.';
COMMENT ON COLUMN role_assignment.role_id IS 'Vai trò được giao.';
COMMENT ON COLUMN role_assignment.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN role_assignment.updated_at IS 'Thời điểm sửa gần nhất.';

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
