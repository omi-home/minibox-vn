ALTER TABLE refresh_session ADD COLUMN authentication_methods text[] NOT NULL DEFAULT '{pwd}';

COMMENT ON COLUMN refresh_session.authentication_methods IS 'Phương thức xác thực của phiên: pwd (mật khẩu), mfa (mã hai lớp).';
