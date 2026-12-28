import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { createGoTestReader } from "./goTestOutput.mjs";
import { withTestContainers } from "./testContainers.mjs";
import { run, assertRan } from "./run.mjs";

/**
 * rabbitmqPackages quét backend tại cwd tìm gói có file mang build tag rabbitmq.
 * Chỉ dòng `//go:build rabbitmq` đứng độc lập mới tính; tag tổ hợp ở file khác bị bỏ qua.
 * @param {string} cwd
 * @returns {string[]}
 */
function rabbitmqPackages(cwd) {
  const packages = new Set();
  const walk = (dir, rel) => {
    let entries;
    try {
      entries = readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (entry.name.startsWith(".") || entry.name === "node_modules") continue;
      const full = path.join(dir, entry.name);
      const childRel = rel ? `${rel}/${entry.name}` : entry.name;
      if (entry.isDirectory()) {
        walk(full, childRel);
      } else if (entry.isFile() && entry.name.endsWith(".go")) {
        let text;
        try {
          text = readFileSync(full, "utf8");
        } catch {
          continue;
        }
        if (/^\/\/go:build\s+rabbitmq\s*$/m.test(text)) packages.add(`./${path.posix.dirname(childRel)}`);
      }
    }
  };
  walk(cwd, "");
  return [...packages].sort();
}

/**
 * rabbitmqTests chạy các test Go mang build tag rabbitmq trong cwd.
 * Thiếu TEST_RABBITMQ_URL hoặc TEST_DATABASE_URL thì dựng container tạm tương ứng
 * qua testContainers (cổng ngẫu nhiên trên 127.0.0.1, tên minibox-test-*), luôn xóa
 * đúng container đã dựng kể cả khi test hỏng. Docker không chạy, container quá
 * readyTimeoutMs không sẵn sàng, hoặc không có test nào đều trả mã khác 0.
 * @param {string} cwd thư mục backend (src/backend)
 * @param {{run?: typeof run, env?: NodeJS.ProcessEnv, freePort?: () => Promise<number>, readyTimeoutMs?: number, sleep?: (ms: number) => Promise<void>, now?: () => number, signals?: import("node:events").EventEmitter, exit?: (code: number) => void}} [deps]
 * @returns {Promise<number>}
 */
export async function rabbitmqTests(cwd, deps = {}) {
  const runner = deps.run ?? run;
  const env = deps.env ?? process.env;
  const packages = rabbitmqPackages(cwd);
  if (packages.length === 0) {
    console.error("nhóm rabbitmq không có test nào (không có file mang tag rabbitmq)");
    return 1;
  }
  return withTestContainers(env, deps, async (testEnv) => {
    const reader = createGoTestReader((s) => process.stdout.write(s), { printPass: true });
    const code = await runner("go", ["test", "-json", "-tags", "rabbitmq", ...packages], {
      cwd,
      env: testEnv,
      onStdout: (s) => reader.push(s),
    });
    reader.end();
    if (code !== 0) return code;
    assertRan("rabbitmq", reader.count);
    process.stdout.write(`rabbitmq: ${reader.count} test đã chạy\n`);
    return 0;
  });
}
