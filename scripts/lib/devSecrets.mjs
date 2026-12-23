import { generateKeyPairSync, randomBytes } from "node:crypto";
import { chmod, mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { ROLES, ensurePasswords } from "../../database/bootstrap/run.mjs";

/** DB_HOST là tên service PostgreSQL trong compose. */
export const DB_HOST = "database-postgres:5432";

/**
 * databaseUrl dựng chuỗi kết nối tới database `minibox` cho một role.
 * Mật khẩu base64url nên không cần mã hóa thêm trong URL.
 * @param {string} role
 * @param {string} password
 * @returns {string}
 */
export function databaseUrl(role, password) {
  return `postgres://${role}:${password}@${DB_HOST}/minibox`;
}

/**
 * readPassword đọc `<role>.password` trong dir.
 * @param {string} dir
 * @param {string} role
 * @returns {Promise<string>}
 */
export async function readPassword(dir, role) {
  return (await readFile(path.join(dir, `${role}.password`), "utf8")).trim();
}

/** writeOnce ghi file khi chưa có; file đã có được giữ nguyên. */
async function writeOnce(file, make) {
  try {
    await writeFile(file, make(), { mode: 0o644, flag: "wx" });
  } catch (e) {
    if (e.code !== "EEXIST") throw e;
  }
}

/**
 * ensureDevSecrets tạo secret còn thiếu của stack dev trong dir (quyền 700):
 * mật khẩu 24 role, `POSTGRES_PASSWORD`, `JWT_SIGNING_KEY` (PEM EC P-256),
 * `ADMIN_SESSION_KEY` và `MFA_ENCRYPTION_KEY` (32 byte, base64),
 * và `identity.DATABASE_URL`.
 * Secret đã có được giữ nguyên. File gắn vào container có quyền 644 vì
 * service chạy bằng user không phải chủ file; thư mục 700 chặn người khác trên máy.
 * @param {string} dir
 * @returns {Promise<void>}
 */
export async function ensureDevSecrets(dir) {
  await mkdir(dir, { recursive: true, mode: 0o700 });
  await chmod(dir, 0o700);
  await ensurePasswords(dir, ROLES);
  await writeOnce(path.join(dir, "POSTGRES_PASSWORD"), () => randomBytes(32).toString("base64url") + "\n");
  await writeOnce(path.join(dir, "ADMIN_SESSION_KEY"), () => randomBytes(32).toString("base64") + "\n");
  await writeOnce(path.join(dir, "MFA_ENCRYPTION_KEY"), () => randomBytes(32).toString("base64") + "\n");
  await writeOnce(path.join(dir, "JWT_SIGNING_KEY"), () =>
    generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ type: "pkcs8", format: "pem" }),
  );
  const url = path.join(dir, "identity.DATABASE_URL");
  const want = databaseUrl("identity_app", await readPassword(dir, "identity_app")) + "\n";
  const have = await readFile(url, "utf8").catch(() => "");
  if (have !== want) await writeFile(url, want, { mode: 0o644 });
}
