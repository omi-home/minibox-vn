import { spawnSync } from "node:child_process";
import { mkdtemp } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { stackDown, stackUp } from "./dev.mjs";
import { run } from "./lib/run.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

/** E2E_PROJECT là project compose riêng của E2E (không đụng stack dev). */
export const E2E_PROJECT = "minibox-e2e";

/** E2E là cấu hình stack E2E: cổng khác stack dev (admin 3101, PostgreSQL 5433). */
export const E2E = {
  project: E2E_PROJECT,
  ports: { admin: 3111, postgres: 5443 },
};

/** EMAIL là tài khoản chủ shop mà E2E tự tạo bằng lệnh create-owner trước mỗi lần chạy. */
const EMAIL = "chu@minibox.vn";

/** PASSWORD là mật khẩu đặt lúc kích hoạt trong E2E (đủ dài, không phổ biến). */
const PASSWORD = "MatKhauE2E!2026-dai-du-de-dang-nhap";

/**
 * playwrightCommand chạy Playwright CLI trong thư mục e2e, không qua shell.
 * @param {string[]} args
 * @param {{env?: NodeJS.ProcessEnv}} [opts]
 * @returns {Promise<number>}
 */
async function playwrightCommand(args, opts = {}) {
  const cwd = path.join(root, "src", "frontend", "e2e");
  return run(process.execPath, [path.join(cwd, "node_modules", "@playwright", "test", "cli.js"), "test", ...args], {
    cwd,
    env: { ...process.env, ...(opts.env ?? {}) },
  });
}

/**
 * buildImages dựng image đúng tag mà stack E2E chạy (đồng bộ với `stackUp`).
 * @returns {Promise<number>}
 */
async function buildImages() {
  const tag = process.env.MINIBOX_TAG || "latest";
  return run(process.execPath, [path.join(root, "scripts", "images.mjs"), "--tag", tag], { cwd: root });
}

/**
 * createOwnerLink tạo chủ shop bằng lệnh `identity --create-owner` trong container
 * của project E2E rồi trả link kích hoạt (dòng duy nhất link in ra stdout).
 * Link chứa token nên nó chỉ đi qua stdout nội bộ của runner → Playwright, không log ra ngoài.
 * @param {string} project
 * @param {string} secretsDir
 * @returns {Promise<string>}
 */
function createOwnerLink(project, secretsDir) {
  const r = spawnSync(
    "docker",
    [
      "compose", "-p", project,
      "-f", path.join(root, "deploy", "compose.yaml"),
      "-f", path.join(root, "deploy", "dev", "compose.yaml"),
      "exec", "-T", "identity", "/app", "--create-owner", "--email", EMAIL,
    ],
    {
      encoding: "utf8",
      env: {
        ...process.env,
        COMPOSE_PROJECT_NAME: project,
        SECRETS_DIR: secretsDir,
        ADMIN_PORT: String(E2E.ports.admin),
        POSTGRES_PORT: String(E2E.ports.postgres),
        ADMIN_ORIGIN: `http://localhost:${E2E.ports.admin}`,
        MINIBOX_TAG: process.env.MINIBOX_TAG || "latest",
      },
    },
  );
  if (r.status !== 0) throw new Error(r.stderr?.trim() || "create-owner thất bại");
  const link = r.stdout.trim();
  if (!/^https?:\/\//.test(link)) throw new Error("create-owner không trả link kích hoạt");
  return link;
}

const defaultDeps = {
  stackUp,
  stackDown,
  playwright: playwrightCommand,
  buildImages,
  activationLink: (project, secretsDir) => createOwnerLink(project, secretsDir),
  tmpdir: () => mkdtemp(path.join(os.tmpdir(), "minibox-e2e-")),
  log: console.log,
};

/**
 * runE2e dựng stack project `minibox-e2e`, tạo chủ shop, chạy Playwright.
 * Luôn hạ stack (kể cả khi Playwright hỏng hoặc dựng stack hỏng); mã thoát trả về là của Playwright.
 * @param {string[]} [argv] - args thêm truyền thẳng cho Playwright (vd. lọc test).
 * @param {object} [deps] - các hàm hạ tầng để test giả lập.
 * @returns {Promise<number>}
 */
export async function runE2e(argv = [], deps = {}) {
  const d = { ...defaultDeps, ...deps };
  const secretsDir = await d.tmpdir();
  const stack = { project: E2E_PROJECT, ports: E2E.ports, secretsDir };
  let playwrightCode = 1;
  try {
    if ((await d.buildImages()) !== 0) throw new Error("dựng image thất bại");
    await d.stackUp(stack);
    const link = d.activationLink(E2E_PROJECT, secretsDir);
    playwrightCode = await d.playwright(["--trace=on-first-retry", ...argv], {
      env: {
        E2E_BASE_URL: `http://localhost:${E2E.ports.admin}`,
        E2E_ACTIVATION_URL: link,
        E2E_EMAIL: EMAIL,
        E2E_PASSWORD: PASSWORD,
      },
    });
    return playwrightCode;
  } catch (e) {
    d.log(`e2e: ${e.message}`);
    return playwrightCode;
  } finally {
    try {
      await d.stackDown({ project: E2E_PROJECT, volumes: true });
    } catch (e) {
      d.log(`hạ stack e2e lỗi: ${e.message}`);
    }
  }
}

/**
 * main chạy E2E thật: dựng image → lên stack e2e → tạo chủ shop lấy link → Playwright → hạ stack.
 * Mã thoát là của Playwright; link kích hoạt chỉ truyền qua biến môi trường cho Playwright.
 * @param {string[]} [argv]
 * @returns {Promise<number>}
 */
export async function main(argv = []) {
  return runE2e(argv);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).then((c) => process.exit(c));
}
