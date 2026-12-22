import { spawn } from "node:child_process";
import { createHash, createHmac, pbkdf2Sync, randomBytes } from "node:crypto";
import { chmod, mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const ENVS = ["dev", "staging", "production"];
const SERVICES = [
  "identity", "catalog", "content", "order", "payment", "minixu",
  "inventory", "farm", "purchasing", "finance", "support", "localization",
];

/** ROLES là 24 role `<svc>_migrator` và `<svc>_app` của cụm. */
export const ROLES = SERVICES.flatMap((s) => [`${s}_migrator`, `${s}_app`]);

/**
 * ensurePasswords tạo `<role>.password` (32 byte ngẫu nhiên, base64url, quyền 600)
 * cho role chưa có file; file đã có được giữ nguyên.
 * @param {string} dir
 * @param {string[]} roles
 * @returns {Promise<void>}
 */
export async function ensurePasswords(dir, roles) {
  await mkdir(dir, { recursive: true });
  for (const role of roles) {
    const file = path.join(dir, `${role}.password`);
    try {
      await writeFile(file, randomBytes(32).toString("base64url") + "\n", { mode: 0o600, flag: "wx" });
    } catch (e) {
      if (e.code !== "EEXIST") throw e;
    }
    await chmod(file, 0o600);
  }
}

/**
 * scramVerifier dựng verifier SCRAM-SHA-256 của PostgreSQL (RFC 5802/7677) để
 * `ALTER ROLE ... PASSWORD` không bao giờ nhận mật khẩu rõ.
 * @param {string} password
 * @param {Buffer} [salt] 16 byte ngẫu nhiên khi bỏ trống
 * @param {number} [iterations]
 * @returns {string}
 */
export function scramVerifier(password, salt = randomBytes(16), iterations = 4096) {
  const hmac = (key, msg) => createHmac("sha256", key).update(msg).digest();
  const salted = pbkdf2Sync(password.normalize("NFKC"), salt, iterations, 32, "sha256");
  const stored = createHash("sha256").update(hmac(salted, "Client Key")).digest();
  const server = hmac(salted, "Server Key");
  return `SCRAM-SHA-256$${iterations}:${salt.toString("base64")}$${stored.toString("base64")}:${server.toString("base64")}`;
}

/** psqlExec chạy `docker exec -i ... psql`, đưa SQL qua stdin; trả mã thoát. */
function psqlExec(args, input) {
  return new Promise((resolve) => {
    const child = spawn("docker", args, { stdio: ["pipe", "inherit", "inherit"], shell: false });
    child.on("error", (e) => {
      console.error(`không chạy được docker: ${e.message}`);
      resolve(1);
    });
    child.on("close", (code) => resolve(code ?? 1));
    child.stdin.on("error", () => {});
    child.stdin.end(input);
  });
}

/**
 * bootstrap tạo mật khẩu còn thiếu, rồi đẩy bootstrap.sql và lệnh đặt mật khẩu role
 * qua stdin vào psql của container (mặc định `minibox-vn-<env>-database-postgres`).
 * @param {string} env
 * @param {string} secretsDir
 * @param {(args: string[], input: string) => Promise<number>} [exec]
 * @param {string} [container]
 * @returns {Promise<void>}
 */
export async function bootstrap(env, secretsDir, exec = psqlExec, container = `minibox-vn-${env}-database-postgres`) {
  if (!ENVS.includes(env)) throw new Error(`env phải là ${ENVS.join("|")}, nhận được "${env}"`);
  if (!/^[A-Za-z0-9][A-Za-z0-9_.-]*$/.test(container)) throw new Error(`tên container không hợp lệ: "${container}"`);
  await ensurePasswords(secretsDir, ROLES);
  let sql = await readFile(path.join(here, "bootstrap.sql"), "utf8");
  const passwords = [];
  for (const role of ROLES) {
    const name = `${role}.password`;
    const pw = (await readFile(path.join(secretsDir, name), "utf8")).replace(/\n$/, "");
    if (!/^[A-Za-z0-9_-]{43,}$/.test(pw)) throw new Error(`file mật khẩu không hợp lệ: ${name}`);
    passwords.push([role, pw]);
  }
  // Verifier chỉ có [A-Za-z0-9+/=$:-]: an toàn trong chuỗi SQL.
  for (const [role, pw] of passwords) sql += `\nALTER ROLE ${role} PASSWORD '${scramVerifier(pw)}';\n`;
  const args = [
    "exec", "-i", container,
    "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "minibox",
  ];
  if ((await exec(args, sql)) !== 0) throw new Error("psql thất bại");
}

/**
 * secretsDirFromArgs lấy thư mục sau `--secrets`; mặc định `deploy/<env>/secrets`.
 * @param {string} env
 * @param {string[]} rest
 * @returns {string}
 */
export function secretsDirFromArgs(env, rest) {
  const i = rest.indexOf("--secrets");
  if (i < 0) return path.resolve(here, "..", "..", "deploy", String(env), "secrets");
  if (!rest[i + 1] || rest[i + 1].startsWith("--")) throw new Error("cần thư mục sau --secrets");
  return rest[i + 1];
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [env, ...rest] = process.argv.slice(2);
  try {
    await bootstrap(env, secretsDirFromArgs(env, rest));
  } catch (e) {
    console.error(e.message);
    process.exit(1);
  }
}
