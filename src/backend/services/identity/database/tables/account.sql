CREATE TABLE account (
    id               uuid        NOT NULL,
    kind             text        NOT NULL,
    email            text        NOT NULL,
    email_normalized text        NOT NULL,
    username         text,
    display_name     text        NOT NULL,
    password_hash    text,
    status           text        NOT NULL,
    version          integer     NOT NULL DEFAULT 1,
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    CONSTRAINT pk_account PRIMARY KEY (id),
    CONSTRAINT uq_account_email_normalized UNIQUE (email_normalized),
    CONSTRAINT uq_account_username UNIQUE (username),
    CONSTRAINT ck_account_kind CHECK (kind IN ('customer', 'staff')),
    CONSTRAINT ck_account_status CHECK (status IN ('pending', 'active', 'locked'))
);

COMMENT ON TABLE account IS 'Tài khoản đăng nhập của khách hàng hoặc nhân viên.';
COMMENT ON COLUMN account.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN account.kind IS 'Loại tài khoản: customer hoặc staff.';
COMMENT ON COLUMN account.email IS 'Email như người dùng nhập, dùng để hiển thị và gửi thư.';
COMMENT ON COLUMN account.email_normalized IS 'Email đã chuẩn hóa, duy nhất, dùng để tra cứu.';
COMMENT ON COLUMN account.username IS 'Tên đăng nhập, duy nhất; null khi tài khoản không dùng tên đăng nhập.';
COMMENT ON COLUMN account.display_name IS 'Tên hiển thị.';
COMMENT ON COLUMN account.password_hash IS 'Băm mật khẩu; null khi chưa kích hoạt.';
COMMENT ON COLUMN account.status IS 'Trạng thái: pending, active hoặc locked.';
COMMENT ON COLUMN account.version IS 'Số phiên bản để khóa lạc quan, bắt đầu từ 1.';
COMMENT ON COLUMN account.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN account.updated_at IS 'Thời điểm sửa gần nhất.';
