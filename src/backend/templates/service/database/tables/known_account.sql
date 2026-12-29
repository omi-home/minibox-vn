CREATE TABLE known_account (
    id            uuid        NOT NULL,
    kind          text        NOT NULL,
    registered_at timestamptz NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    CONSTRAINT pk_known_account PRIMARY KEY (id),
    CONSTRAINT ck_known_account_kind CHECK (kind IN ('customer', 'staff'))
);

COMMENT ON TABLE known_account IS 'Tài khoản đã biết qua sự kiện, để biết người dùng mà không cần đọc schema identity.';
COMMENT ON COLUMN known_account.id IS 'not a foreign key: id tài khoản của identity.AccountRegistered.v1, tài khoản nằm ở schema khác nên không có khóa ngoại tới bảng đó.';
COMMENT ON COLUMN known_account.kind IS 'Loại tài khoản: customer hoặc staff.';
COMMENT ON COLUMN known_account.registered_at IS 'Thời điểm đăng ký tài khoản trong sự kiện.';
COMMENT ON COLUMN known_account.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN known_account.updated_at IS 'Thời điểm sửa gần nhất.';
