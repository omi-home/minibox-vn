import { existsSync, readdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { GROUPS } from "./lib/groups.mjs";
import { goLint } from "./lib/goLint.mjs";
import { prepareGoCoverage } from "./lib/goCoverage.mjs";
import { createGoTestReader } from "./lib/goTestOutput.mjs";
import { rabbitmqTests } from "./lib/rabbitmqTests.mjs";
import { run, assertRan } from "./lib/run.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const at = (...p) => path.join(root, ...p);

function hasGo(dir) {
  if (!existsSync(dir)) return false;
  return readdirSync(dir, { withFileTypes: true, recursive: true }).some(
    (e) => e.isFile() && e.name.endsWith(".go"),
  );
}

async function goTests() {
  const cwd = at("src", "backend");
  if (!hasGo(cwd)) return null;
  if ((await goLint(cwd)) !== 0) return 1;
  const profile = prepareGoCoverage(root);
  const reader = createGoTestReader((s) => process.stdout.write(s));
  // -count=1 bỏ cache: cache không thấy mã nguồn mà test đọc qua tiến trình con (go list, codegen).
  const code = await run("go", ["test", "-count=1", "-json", `-coverprofile=${profile}`, "./..."], {
    cwd,
    onStdout: (s) => reader.push(s),
  });
  reader.end();
  if (code !== 0) return code;
  assertRan("go", reader.count);
  return 0;
}

/** scriptTests chạy test của nhóm scripts và báo lỗi khi không có test nào. */
async function scriptTests() {
  let out = "";
  const code = await run(process.execPath, ["--test", "--test-reporter=tap", "scripts/tests/*.test.mjs"], {
    cwd: root,
    onStdout: (s) => {
      out += s;
      process.stdout.write(s);
    },
  });
  if (code !== 0) return code;
  const m = /^# tests (\d+)$/m.exec(out);
  assertRan("scripts", m ? Number(m[1]) : 0);
  return 0;
}

// Mỗi nhóm trả null khi chưa có mã nguồn, ngược lại trả mã thoát.
const runners = {
  scripts: scriptTests,
  contracts: () =>
    existsSync(at("scripts", "contracts.mjs"))
      ? run(process.execPath, ["scripts/contracts.mjs"], { cwd: root })
      : null,
  go: goTests,
  rabbitmq: () => rabbitmqTests(at("src", "backend")),
  frontend: async () => {
    const cwd = at("src", "frontend");
    if (!existsSync(at("src", "frontend", "package.json"))) return null;
    for (const args of [["install", "--frozen-lockfile"], ["-r", "--if-present", "lint"], ["-r", "--if-present", "typecheck"], ["-r", "test"]]) {
      const code = await run("pnpm", args, { cwd });
      if (code !== 0) return code;
    }
    return 0;
  },
  e2e: () =>
    existsSync(at("scripts", "e2e.mjs")) ? run(process.execPath, ["scripts/e2e.mjs"], { cwd: root }) : null,
};

const wanted = process.argv.slice(2);
const bad = wanted.filter((g) => !GROUPS.includes(g));
if (bad.length) {
  console.error(`nhóm không hợp lệ: ${bad.join(", ")} (có: ${GROUPS.join(", ")})`);
  process.exit(2);
}

let failed = false;
for (const g of wanted.length ? GROUPS.filter((x) => wanted.includes(x)) : GROUPS) {
  let code;
  try {
    code = await runners[g]();
  } catch (e) {
    console.error(e.message);
    code = 1;
  }
  if (code === null) console.log(`bỏ qua ${g}`);
  else if (code !== 0) {
    failed = true;
    console.error(`nhóm ${g} thất bại (mã ${code})`);
  }
}
process.exit(failed ? 1 : 0);
