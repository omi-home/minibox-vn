import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { createInterface } from "node:readline/promises";
import { fileURLToPath } from "node:url";
import { bootstrap } from "../database/bootstrap/run.mjs";
import { databaseUrl, ensureDevSecrets, readPassword } from "./lib/devSecrets.mjs";
import { provisionRabbitmq } from "./lib/rabbitmq.mjs";
import { run } from "./lib/run.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

/** DEV_PROJECT là project compose của môi trường dev; `reset` chỉ nhắm project này. */
export const DEV_PROJECT = "minibox-vn-dev";

/** DEV là cấu hình stack dev: admin ở http://localhost:3101, PostgreSQL ở 127.0.0.1:5433, RabbitMQ ở 127.0.0.1:5673 (quản trị 15673). */
export const DEV = {
  project: DEV_PROJECT,
  ports: { admin: 3101, postgres: 5433, rabbitmq: 5673, rabbitmqManagement: 15673 },
  secretsDir: path.join(root, "deploy", "dev", "secrets"),
};

/** WAIT_SECONDS là thời gian tối đa chờ một bước của stack khỏe. */
const WAIT_SECONDS = 180;

/** ENV_FILE là file cấu hình tùy chọn của stack dev. */
const ENV_FILE = path.join(root, "deploy", "dev", ".env");

/**
 * imageTag tìm tag image như compose: biến `MINIBOX_TAG` của shell, sau đó dòng
 * `MINIBOX_TAG=` trong nội dung deploy/dev/.env, mặc định `latest`.
 * @param {NodeJS.ProcessEnv} env
 * @param {string} envFileText
 * @returns {string}
 */
export function imageTag(env, envFileText) {
  if (env.MINIBOX_TAG) return env.MINIBOX_TAG;
  for (const line of envFileText.split(/\r?\n/)) {
    const m = /^\s*MINIBOX_TAG\s*=\s*(.*?)\s*$/.exec(line);
    if (m) {
      // Giá trị không quote: comment nội dòng (`v2  # note`) không thuộc giá trị, như Compose.
      // Giá trị quote kèm comment (`"v2" # note`): lấy phần trong quote, bỏ comment sau dấu đóng.
      const quoted = /^(["'])(.*?)\1(?:\s+#.*)?$/.exec(m[1].trim());
      let v = quoted ? quoted[2] : m[1];
      if (!quoted) v = v.replace(/\s+#.*$/, "").trim();
      if (v) return v;
    }
  }
  return "latest";
}

/**
 * currentTag là tag image mà stack trên máy này chạy: shell, rồi `deploy/dev/.env`, mặc định `latest`.
 * Mọi nơi dựng image hoặc đặt `MINIBOX_TAG` cho compose đều lấy qua đây để luôn khớp nhau.
 * @returns {string}
 */
export function currentTag() {
  return imageTag(process.env, existsSync(ENV_FILE) ? readFileSync(ENV_FILE, "utf8") : "");
}

/**
 * composeFiles trả cờ `-f` của hai lớp compose và `--env-file` khi có deploy/dev/.env.
 * Export để runner khác (vd. E2E) dùng cùng một bộ file compose với stack dev.
 * @returns {string[]}
 */
export function composeFiles() {
  return [
    "-f", path.join(root, "deploy", "compose.yaml"),
    "-f", path.join(root, "deploy", "dev", "compose.yaml"),
    ...(existsSync(ENV_FILE) ? ["--env-file", ENV_FILE] : []),
  ];
}

/**
 * stackEnv là biến môi trường compose dùng để nội suy file.
 * Export để runner khác dựng cùng một bộ biến (project, cổng, thư mục secret, tag) với `stackUp`/`stackDown`.
 * @param {{project: string, ports: {admin: number, postgres: number, rabbitmq: number, rabbitmqManagement: number}, secretsDir: string}} options
 * @param {NodeJS.ProcessEnv} [extra]
 * @returns {NodeJS.ProcessEnv}
 */
export function stackEnv({ project, ports, secretsDir }, extra = {}) {
  return {
    ...process.env,
    COMPOSE_PROJECT_NAME: project,
    SECRETS_DIR: secretsDir,
    ADMIN_PORT: String(ports.admin),
    POSTGRES_PORT: String(ports.postgres),
    RABBITMQ_PORT: String(ports.rabbitmq),
    RABBITMQ_MANAGEMENT_PORT: String(ports.rabbitmqManagement),
    ADMIN_ORIGIN: `http://localhost:${ports.admin}`,
    // Đặt rõ để compose và `scripts/images.mjs --tag` luôn dùng cùng một tag.
    MINIBOX_TAG: currentTag(),
    ...extra,
  };
}

/** askLine hỏi một câu trên terminal và trả câu trả lời. */
async function askLine(question) {
  const rl = createInterface({ input: process.stdin, output: process.stdout });
  try {
    return await rl.question(question);
  } finally {
    rl.close();
  }
}

const defaultDeps = {
  run,
  ensureSecrets: ensureDevSecrets,
  provisionRabbitmq,
  // bootstrapExec undefined: bootstrap tự chạy `docker exec` vào container được chỉ.
  bootstrapExec: undefined,
  ask: askLine,
  log: console.log,
  stack: DEV,
};

/**
 * stackUp dựng stack theo thứ tự: secret → PostgreSQL → bootstrap → migrate →
 * RabbitMQ → provision → phần còn lại. Mỗi bước `up` chờ healthcheck tối đa 3
 * phút; bước lỗi (kể cả provision) thì in log của stack và báo lỗi, dừng trước
 * `rest`.
 * @param {{project: string, ports: {admin: number, postgres: number, rabbitmq: number, rabbitmqManagement: number}, secretsDir: string}} options
 * @param {Partial<typeof defaultDeps>} [deps]
 * @returns {Promise<void>}
 */
export async function stackUp(options, deps = {}) {
  const d = { ...defaultDeps, ...deps };
  const compose = (args, extra) =>
    d.run("docker", ["compose", "-p", options.project, ...composeFiles(), ...args], { env: stackEnv(options, extra) });
  const fail = async (message) => {
    await compose(["logs", "--no-color", "--tail", "200"]);
    throw new Error(message);
  };
  const up = ["up", "--detach", "--wait", "--wait-timeout", String(WAIT_SECONDS)];

  await d.ensureSecrets(options.secretsDir);
  if ((await compose([...up, "database-postgres"])) !== 0) await fail("PostgreSQL chưa khỏe sau 3 phút");
  await bootstrap("dev", options.secretsDir, d.bootstrapExec, `${options.project}-database-postgres`);
  // Mật khẩu migrator đi qua biến môi trường: `-e TÊN` không có giá trị lấy từ env của docker.
  const migrator = databaseUrl("identity_migrator", await readPassword(options.secretsDir, "identity_migrator"));
  const migrate = ["run", "--rm", "--no-deps", "-e", "MINIBOX_MIGRATOR_CONNECTION", "identity", "--migrate"];
  if ((await compose(migrate, { MINIBOX_MIGRATOR_CONNECTION: migrator })) !== 0) await fail("migrate identity thất bại");
  if ((await compose([...up, "infra-rabbitmq"])) !== 0) await fail("RabbitMQ chưa khỏe sau 3 phút");
  try {
    await d.provisionRabbitmq(`${options.project}-infra-rabbitmq`, options.secretsDir);
  } catch (e) {
    await fail(e.message);
  }
  if ((await compose(up)) !== 0) await fail("stack chưa khỏe sau 3 phút");
}

/**
 * stackDown dừng và xóa container của project; `volumes` thì xóa cả dữ liệu.
 * @param {{project: string, volumes: boolean}} options
 * @param {Partial<typeof defaultDeps>} [deps]
 * @returns {Promise<void>}
 */
export async function stackDown({ project, volumes }, deps = {}) {
  const d = { ...defaultDeps, ...deps };
  // Cổng và thư mục secret chỉ để compose nội suy được file; `down` không dùng chúng.
  const args = ["compose", "-p", project, ...composeFiles(), "down", "--remove-orphans", ...(volumes ? ["--volumes"] : [])];
  if ((await d.run("docker", args, { env: stackEnv({ ...DEV, project }) })) !== 0) throw new Error(`không dừng được ${project}`);
}

/**
 * reset xóa stack và dữ liệu của project minibox-vn-dev (không nhận project khác).
 * Không có `--yes` thì hỏi trước; trả false khi người dùng không đồng ý.
 * @param {string[]} argv
 * @param {Partial<typeof defaultDeps>} [deps]
 * @returns {Promise<boolean>}
 */
export async function reset(argv, deps = {}) {
  const d = { ...defaultDeps, ...deps };
  if (!argv.includes("--yes")) {
    const answer = await d.ask(`Xóa container và toàn bộ dữ liệu của project ${DEV_PROJECT}? Gõ "y" để tiếp tục: `);
    if (!/^(y|yes|có)$/i.test(answer.trim())) {
      d.log("Đã hủy.");
      return false;
    }
  }
  await stackDown({ project: DEV_PROJECT, volumes: true }, d);
  return true;
}

const USAGE = "Cách dùng: node scripts/dev.mjs [up|down|reset [--yes]] | create-owner <email>";

/**
 * main chạy một lệnh của dev.mjs và trả mã thoát (2 khi sai cách dùng).
 * @param {string[]} argv
 * @param {Partial<typeof defaultDeps>} [deps]
 * @returns {Promise<number>}
 */
export async function main(argv, deps = {}) {
  const d = { ...defaultDeps, ...deps };
  const [cmd = "up", ...rest] = argv;
  try {
    switch (cmd) {
      case "up": {
        const images = [path.join(root, "scripts", "images.mjs"), "--tag", currentTag()];
        const built = await d.run(process.execPath, images, { cwd: root });
        if (built !== 0) return built;
        await stackUp(d.stack, d);
        d.log(`Admin: http://localhost:${d.stack.ports.admin}\nPostgreSQL: 127.0.0.1:${d.stack.ports.postgres}\nRabbitMQ: 127.0.0.1:${d.stack.ports.rabbitmq} (quản trị http://127.0.0.1:${d.stack.ports.rabbitmqManagement})`);
        return 0;
      }
      case "down":
        await stackDown({ project: DEV_PROJECT, volumes: false }, d);
        return 0;
      case "reset":
        await reset(rest, d);
        return 0;
      case "create-owner": {
        const email = rest[0] ?? "";
        // Chỉ ký tự an toàn: trên Windows lệnh đi qua cmd.exe.
        if (!/^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+$/.test(email)) {
          console.error(USAGE);
          return 2;
        }
        const args = ["compose", "-p", DEV_PROJECT, ...composeFiles(), "exec", "-T", "identity", "/app", "--create-owner", "--email", email];
        return await d.run("docker", args, { env: stackEnv(DEV) });
      }
      default:
        console.error(USAGE);
        return 2;
    }
  } catch (e) {
    console.error(e.message);
    return 1;
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).then((c) => process.exit(c));
}
