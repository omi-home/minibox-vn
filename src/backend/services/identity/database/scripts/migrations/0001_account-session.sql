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
CREATE TABLE activation_token (
    id         uuid        NOT NULL,
    account_id uuid        NOT NULL,
    token_hash text        NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_activation_token PRIMARY KEY (id),
    CONSTRAINT uq_activation_token_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_activation_token_account FOREIGN KEY (account_id) REFERENCES account (id)
);

CREATE INDEX ix_activation_token_account_id ON activation_token (account_id);

COMMENT ON TABLE activation_token IS 'Token kích hoạt tài khoản dùng một lần; chỉ lưu SHA-256 của token.';
COMMENT ON COLUMN activation_token.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN activation_token.account_id IS 'Tài khoản được kích hoạt.';
COMMENT ON COLUMN activation_token.token_hash IS 'SHA-256 của token, duy nhất.';
COMMENT ON COLUMN activation_token.expires_at IS 'Thời điểm token hết hạn.';
COMMENT ON COLUMN activation_token.used_at IS 'Thời điểm token được dùng; null khi chưa dùng.';
COMMENT ON COLUMN activation_token.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN activation_token.updated_at IS 'Thời điểm sửa gần nhất.';
CREATE TABLE refresh_session (
    id                uuid        NOT NULL,
    account_id        uuid        NOT NULL,
    authenticated_at  timestamptz NOT NULL,
    last_refreshed_at timestamptz NOT NULL,
    expires_at        timestamptz NOT NULL,
    revoked_at        timestamptz,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    CONSTRAINT pk_refresh_session PRIMARY KEY (id),
    CONSTRAINT fk_refresh_session_account FOREIGN KEY (account_id) REFERENCES account (id)
);

CREATE INDEX ix_refresh_session_account_id ON refresh_session (account_id);

COMMENT ON TABLE refresh_session IS 'Phiên đăng nhập; mỗi phiên có một chuỗi refresh token xoay vòng.';
COMMENT ON COLUMN refresh_session.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN refresh_session.account_id IS 'Tài khoản sở hữu phiên.';
COMMENT ON COLUMN refresh_session.authenticated_at IS 'Thời điểm xác thực bằng mật khẩu.';
COMMENT ON COLUMN refresh_session.last_refreshed_at IS 'Thời điểm làm mới gần nhất.';
COMMENT ON COLUMN refresh_session.expires_at IS 'Thời điểm phiên hết hạn tuyệt đối.';
COMMENT ON COLUMN refresh_session.revoked_at IS 'Thời điểm phiên bị thu hồi; null khi còn hiệu lực.';
COMMENT ON COLUMN refresh_session.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN refresh_session.updated_at IS 'Thời điểm sửa gần nhất.';
CREATE TABLE refresh_token (
    id         uuid        NOT NULL,
    session_id uuid        NOT NULL,
    token_hash text        NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_refresh_token PRIMARY KEY (id),
    CONSTRAINT uq_refresh_token_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_refresh_token_session FOREIGN KEY (session_id) REFERENCES refresh_session (id)
);

CREATE INDEX ix_refresh_token_session_id ON refresh_token (session_id);

COMMENT ON TABLE refresh_token IS 'Refresh token dùng một lần; chỉ lưu SHA-256 của token.';
COMMENT ON COLUMN refresh_token.id IS 'Khóa chính UUIDv7 do Go sinh.';
COMMENT ON COLUMN refresh_token.session_id IS 'Phiên chứa token.';
COMMENT ON COLUMN refresh_token.token_hash IS 'SHA-256 của token, duy nhất.';
COMMENT ON COLUMN refresh_token.used_at IS 'Thời điểm token được đổi lấy token mới; null khi chưa dùng.';
COMMENT ON COLUMN refresh_token.created_at IS 'Thời điểm tạo.';
COMMENT ON COLUMN refresh_token.updated_at IS 'Thời điểm sửa gần nhất.';
