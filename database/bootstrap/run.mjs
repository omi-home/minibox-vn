import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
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
 * qua stdin vào psql của container `minibox-<env>-database-postgres`.
 * @param {string} env
 * @param {string} secretsDir
 * @param {(args: string[], input: string) => Promise<number>} [exec]
 * @returns {Promise<void>}
 */
export async function bootstrap(env, secretsDir, exec = psqlExec) {
  if (!ENVS.includes(env)) throw new Error(`env phải là ${ENVS.join("|")}, nhận được "${env}"`);
  await ensurePasswords(secretsDir, ROLES);
  let sql = await readFile(path.join(here, "bootstrap.sql"), "utf8");
  for (const role of ROLES) {
    const pw = (await readFile(path.join(secretsDir, `${role}.password`), "utf8")).trim();
    // base64url chỉ có [A-Za-z0-9_-]: an toàn trong chuỗi SQL.
    if (!/^[A-Za-z0-9_-]+$/.test(pw)) throw new Error(`mật khẩu của ${role} không phải base64url`);
    sql += `\nALTER ROLE ${role} PASSWORD '${pw}';\n`;
  }
  const args = [
    "exec", "-i", `minibox-${env}-database-postgres`,
    "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "minibox",
  ];
  if ((await exec(args, sql)) !== 0) throw new Error("psql thất bại");
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [env, ...rest] = process.argv.slice(2);
  const i = rest.indexOf("--secrets");
  const dir = i >= 0 ? rest[i + 1] : path.resolve(here, "..", "..", "deploy", String(env), "secrets");
  try {
    await bootstrap(env, dir);
  } catch (e) {
    console.error(e.message);
    process.exit(1);
  }
}
