ALTER TABLE refresh_session ADD COLUMN authentication_methods text[] NOT NULL DEFAULT '{32}';

COMMENT ON COLUMN refresh_session.authentication_methods IS 'Chuỗi xác thực của phiên; phiên trước MFA chỉ có 32 (mật khẩu).';
