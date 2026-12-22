import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import path from "node:path";

/** onPath cho biết lệnh có trong PATH không. */
function onPath(cmd) {
  const exts = process.platform === "win32" ? (process.env.PATHEXT ?? ".EXE;.CMD").split(";") : [""];
  return (process.env.PATH ?? "").split(path.delimiter).some((d) => d && exts.some((e) => existsSync(path.join(d, cmd + e))));
}

/**
 * resolveCommand đổi `pnpm` thành `corepack pnpm` khi máy thiếu pnpm.
 * @param {string} cmd
 * @param {string[]} args
 * @param {(cmd: string) => boolean} [has]
 * @returns {[string, string[]]}
 */
export function resolveCommand(cmd, args, has = onPath) {
  return cmd === "pnpm" && !has("pnpm") ? ["corepack", ["pnpm", ...args]] : [cmd, args];
}

/**
 * run chạy một lệnh không qua shell, trả mã thoát (1 khi không khởi động được).
 * Có `onStdout` thì stdout được đưa vào callback thay vì in thẳng.
 * @param {string} cmd
 * @param {string[]} [args]
 * @param {{cwd?: string, env?: NodeJS.ProcessEnv, onStdout?: (chunk: string) => void}} [opts]
 * @returns {Promise<number>}
 */
export function run(cmd, args = [], opts = {}) {
  let [file, argv] = resolveCommand(cmd, args);
  // Windows: pnpm/corepack là file .cmd, spawn không chạy được nếu không có cmd.exe.
  if (process.platform === "win32" && !/\.exe$/i.test(file) && file !== process.execPath) {
    argv = ["/d", "/s", "/c", file, ...argv];
    file = process.env.ComSpec ?? "cmd.exe";
  }
  return new Promise((resolve) => {
    const child = spawn(file, argv, {
      cwd: opts.cwd,
      env: opts.env ?? process.env,
      stdio: ["inherit", opts.onStdout ? "pipe" : "inherit", "inherit"],
      shell: false,
    });
    if (opts.onStdout) {
      child.stdout.setEncoding("utf8");
      child.stdout.on("data", opts.onStdout);
    }
    child.on("error", (e) => {
      console.error(`không chạy được ${cmd}: ${e.message}`);
      resolve(1);
    });
    child.on("close", (code) => resolve(code ?? 1));
  });
}

/**
 * assertRan báo lỗi khi một nhóm có mã nguồn mà chạy ra 0 test.
 * @param {string} group
 * @param {number} count
 */
export function assertRan(group, count) {
  if (count <= 0) throw new Error(`nhóm ${group} không có test nào`);
}
