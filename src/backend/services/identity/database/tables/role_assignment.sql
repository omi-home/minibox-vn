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
