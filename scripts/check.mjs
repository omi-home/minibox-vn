import { execFile } from "node:child_process";
import { appendFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { GROUPS, groupsFor } from "./lib/groups.mjs";
import { run } from "./lib/run.mjs";

/**
 * changedFiles trả các file đổi, thêm, xoá hoặc đổi tên từ chỗ nhánh tách khỏi `base` tới HEAD.
 * Đổi tên được tính là xoá file cũ và thêm file mới, nên cả hai đường dẫn đều có mặt.
 * Ném lỗi khi `base` không tồn tại.
 * @param {string} base
 * @param {string} [cwd]
 * @returns {Promise<string[]>}
 */
export function changedFiles(base, cwd = process.cwd()) {
  return new Promise((resolve, reject) => {
    execFile(
      "git",
      ["-c", "core.quotepath=off", "diff", "--name-only", "--no-renames", `${base}...HEAD`],
      { cwd, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 },
      (err, stdout) => (err ? reject(err) : resolve(stdout.split("\n").filter(Boolean))),
    );
  });
}

/** affectedGroups chọn mọi nhóm khi không so được với `base`. */
async function affectedGroups(base) {
  try {
    return groupsFor(await changedFiles(base));
  } catch {
    console.error(`không so được với ${base}: chọn mọi nhóm`);
    return GROUPS;
  }
}

async function main() {
  const args = process.argv.slice(2);
  const ci = args.includes("--ci");
  const base = args.find((a) => !a.startsWith("--")) ?? "origin/develop";
  const groups = await affectedGroups(base);
  console.log(`nhóm bị ảnh hưởng: ${groups.join(", ") || "(không có)"}`);
  if (ci) {
    if (!process.env.GITHUB_OUTPUT) {
      console.error("thiếu GITHUB_OUTPUT");
      return 2;
    }
    appendFileSync(process.env.GITHUB_OUTPUT, `groups=${JSON.stringify(groups)}\n`);
    return 0;
  }
  if (!groups.length) return 0;
  const test = path.join(path.dirname(fileURLToPath(import.meta.url)), "test.mjs");
  return run(process.execPath, [test, ...groups]);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exit(await main());
}
