import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const scriptsDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const testsDir = path.join(scriptsDir, "tests");

/**
 * runScripts chép scripts/ (không kèm tests) sang thư mục tạm, ghi `files` vào
 * scripts/tests (null: không tạo thư mục tests), rồi chạy `scripts/test.mjs scripts` ở đó.
 * @param {import("node:test").TestContext} t
 * @param {Record<string, string> | null} files
 */
function runScripts(t, files) {
  const dir = mkdtempSync(path.join(tmpdir(), "test-runner-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const scripts = path.join(dir, "scripts");
  cpSync(scriptsDir, scripts, {
    recursive: true,
    filter: (src) => src !== testsDir && !src.startsWith(testsDir + path.sep),
  });
  if (files !== null) {
    mkdirSync(path.join(scripts, "tests"));
    for (const [name, text] of Object.entries(files)) {
      writeFileSync(path.join(scripts, "tests", name), text);
    }
  }
  // Khi test này chạy dưới `node --test`, NODE_TEST_CONTEXT làm `node --test` lồng nhau không chạy test.
  const env = { ...process.env };
  delete env.NODE_TEST_CONTEXT;
  return spawnSync(process.execPath, ["scripts/test.mjs", "scripts"], { cwd: dir, encoding: "utf8", env });
}

test("scripts thoát 1 khi thư mục tests không có file test", (t) => {
  const r = runScripts(t, { ".keep": "" });
  assert.equal(r.status, 1);
  assert.match(r.stderr, /nhóm scripts không có test nào/);
  assert.doesNotMatch(r.stdout + r.stderr, /bỏ qua scripts/);
});

test("scripts thoát 1 khi không có thư mục tests", (t) => {
  const r = runScripts(t, null);
  assert.equal(r.status, 1);
  assert.match(r.stderr, /nhóm scripts không có test nào/);
  assert.doesNotMatch(r.stdout + r.stderr, /bỏ qua scripts/);
});

test("scripts thoát 0 và in kết quả khi test đạt", (t) => {
  const r = runScripts(t, { "ok.test.mjs": 'import test from "node:test";\ntest("đạt", () => {});\n' });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /đạt/);
  assert.match(r.stdout, /^# pass 1$/m);
});

test("scripts thoát 1 khi có test hỏng", (t) => {
  const r = runScripts(t, { "bad.test.mjs": 'import test from "node:test";\ntest("hỏng", () => { throw new Error("x"); });\n' });
  assert.equal(r.status, 1);
  assert.match(r.stdout, /^# fail 1$/m);
  assert.match(r.stderr, /nhóm scripts thất bại \(mã 1\)/);
});
