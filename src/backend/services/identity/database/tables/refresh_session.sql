CREATE TABLE refresh_session (
    id                uuid        NOT NULL,
    account_id        uuid        NOT NULL,
    authenticated_at  timestamptz NOT NULL,
    last_refreshed_at timestamptz NOT NULL,
    expires_at        timestamptz NOT NULL,
    revoked_at        timestamptz,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    authentication_methods text[] NOT NULL DEFAULT '{pwd}',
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
COMMENT ON COLUMN refresh_session.authentication_methods IS 'Phương thức xác thực của phiên: pwd (mật khẩu), mfa (mã hai lớp).';
