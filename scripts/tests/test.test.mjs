import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const scriptsDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const testsDir = path.join(scriptsDir, "tests");

/**
 * copyScripts chép scripts/ (không kèm tests) sang một thư mục tạm và trả thư mục đó.
 * @param {import("node:test").TestContext} t
 */
function copyScripts(t) {
  const dir = mkdtempSync(path.join(tmpdir(), "test-runner-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  cpSync(scriptsDir, path.join(dir, "scripts"), {
    recursive: true,
    filter: (src) => src !== testsDir && !src.startsWith(testsDir + path.sep),
  });
  return dir;
}

/**
 * runScripts chép scripts/ (không kèm tests) sang thư mục tạm, ghi `files` vào
 * scripts/tests (null: không tạo thư mục tests), rồi chạy `scripts/test.mjs scripts` ở đó.
 * @param {import("node:test").TestContext} t
 * @param {Record<string, string> | null} files
 */
function runScripts(t, files) {
  const dir = copyScripts(t);
  const scripts = path.join(dir, "scripts");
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

test("go chạy go test với -count=1 để không đạt giả từ cache", { skip: process.platform === "win32" }, (t) => {
  const dir = copyScripts(t);
  mkdirSync(path.join(dir, "src", "backend"), { recursive: true });
  writeFileSync(path.join(dir, "src", "backend", "a.go"), "package a\n");
  const bin = path.join(dir, "bin");
  mkdirSync(bin);
  writeFileSync(path.join(bin, "golangci-lint"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  writeFileSync(
    path.join(bin, "go"),
    `#!/bin/sh\nprintf '%s\\n' "$@" > "$GO_ARGS"\necho '{"Action":"pass","Package":"a","Test":"TestA"}'\n`,
    { mode: 0o755 },
  );
  const argsFile = path.join(dir, "go-args");
  const r = spawnSync(process.execPath, ["scripts/test.mjs", "go"], {
    cwd: dir,
    encoding: "utf8",
    env: { ...process.env, PATH: bin + path.delimiter + process.env.PATH, GO_ARGS: argsFile },
  });
  assert.equal(r.status, 0, r.stderr);
  const args = readFileSync(argsFile, "utf8").trim().split("\n");
  assert.equal(args[0], "test");
  assert.ok(args.includes("-count=1"), `go ${args.join(" ")}`);
});
