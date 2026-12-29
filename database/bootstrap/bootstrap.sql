-- Bootstrap một database Minibox: 12 schema service, 24 role, extension.
-- Chạy bằng superuser trên database đích. Chạy lại nhiều lần không đổi gì.
-- Role thuộc cả cụm; mật khẩu role do lệnh bootstrap đặt riêng, không nằm ở đây.
--
-- Mỗi service <svc> có:
--   <svc>_migrator  chủ schema <svc>, chạy migration;
--   <svc>_app       role của service lúc chạy: chỉ DML trên bảng và dùng sequence.

BEGIN;

-- PUBLIC không được kết nối, tạo schema hay bảng tạm trong database này,
-- và không dùng schema public.
DO $$
BEGIN
  EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database());
END
$$;
REVOKE ALL ON SCHEMA public FROM PUBLIC;

-- Extension dùng chung đặt trong schema extensions; chỉ catalog được dùng.
CREATE SCHEMA IF NOT EXISTS extensions;
REVOKE ALL ON SCHEMA extensions FROM PUBLIC;
CREATE EXTENSION IF NOT EXISTS unaccent WITH SCHEMA extensions;
CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA extensions;

DO $$
DECLARE
  svc text;
  role text;
  migrator text;
  app text;
  services text[];
BEGIN
  services := ARRAY[
    'identity', 'catalog', 'content', 'order', 'payment', 'minixu',
    'inventory', 'farm', 'purchasing', 'finance', 'support', 'localization'
  ];
  -- Chỉ pgtest đặt tham số minibox.extra_services để dựng thêm schema cho
  -- service ngoài danh sách (service mẫu, service mới); không đặt thì
  -- current_setting trả NULL, text[] || NULL giữ nguyên mảng nên không thêm
  -- gì. Lệnh bootstrap thật không đặt tham số này.
  services := services || string_to_array(current_setting('minibox.extra_services', true), ',');

  FOREACH svc IN ARRAY services LOOP
    migrator := svc || '_migrator';
    app := svc || '_app';

    FOREACH role IN ARRAY ARRAY[migrator, app] LOOP
      IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = role) THEN
        EXECUTE format('CREATE ROLE %I', role);
      END IF;
      EXECUTE format(
        'ALTER ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS',
        role);
      EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), role);
    END LOOP;

    -- Role app thấy bảng của service mình mà không cần ghi tên schema.
    EXECUTE format('ALTER ROLE %I SET search_path = %I', app, svc);

    EXECUTE format('CREATE SCHEMA IF NOT EXISTS %I AUTHORIZATION %I', svc, migrator);
    EXECUTE format('ALTER SCHEMA %I OWNER TO %I', svc, migrator);
    EXECUTE format('REVOKE ALL ON SCHEMA %I FROM PUBLIC', svc);
    EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I', svc, app);

    -- Bảng và sequence do migrator tạo sau này tự cấp cho app.
    EXECUTE format(
      'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA %I '
      'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I',
      migrator, svc, app);
    EXECUTE format(
      'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA %I '
      'GRANT USAGE, SELECT ON SEQUENCES TO %I',
      migrator, svc, app);
  END LOOP;
END
$$;

GRANT USAGE ON SCHEMA extensions TO catalog_migrator, catalog_app;

COMMIT;
