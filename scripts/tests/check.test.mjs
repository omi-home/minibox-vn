import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, renameSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { changedFiles } from "../check.mjs";

const script = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "check.mjs");

function git(cwd, ...args) {
  return execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@t", ...args], { cwd, encoding: "utf8" });
}

function put(dir, rel, text) {
  mkdirSync(path.dirname(path.join(dir, rel)), { recursive: true });
  writeFileSync(path.join(dir, rel), text);
}

/** Dựng repo tạm: nhánh base có 2 file; nhánh work sửa, thêm và đổi tên. */
function fixture() {
  const dir = mkdtempSync(path.join(tmpdir(), "check-"));
  git(dir, "init", "-q", "-b", "base");
  put(dir, "README.md", "a\n");
  put(dir, "src/backend/old.go", "package a\n// nội dung đủ dài để git nhận ra đổi tên\n");
  git(dir, "add", "-A");
  git(dir, "commit", "-q", "-m", "init");
  git(dir, "checkout", "-q", "-b", "work");
  put(dir, "README.md", "b\n");
  put(dir, "src/backend/new.go", "package b\n");
  renameSync(path.join(dir, "src/backend/old.go"), path.join(dir, "src/backend/moved.go"));
  git(dir, "add", "-A");
  git(dir, "commit", "-q", "-m", "work");
  return dir;
}

test("changedFiles trả file đổi, thêm và đổi tên", async () => {
  const dir = fixture();
  const files = await changedFiles("base", dir);
  for (const f of ["README.md", "src/backend/new.go", "src/backend/moved.go", "src/backend/old.go"]) {
    assert.ok(files.includes(f), `thiếu ${f}`);
  }
});

test("--ci ghi groups=[\"go\"] vào $GITHUB_OUTPUT", () => {
  const dir = fixture();
  git(dir, "checkout", "-q", "base");
  git(dir, "checkout", "-q", "-b", "go-only");
  put(dir, "src/backend/x.go", "package x\n");
  git(dir, "add", "-A");
  git(dir, "commit", "-q", "-m", "go");
  const out = path.join(dir, "..", `out-${path.basename(dir)}.txt`);
  writeFileSync(out, "");
  const r = spawnSync(process.execPath, [script, "base", "--ci"], {
    cwd: dir,
    encoding: "utf8",
    env: { ...process.env, GITHUB_OUTPUT: out },
  });
  assert.equal(r.status, 0, r.stderr);
  assert.equal(readFileSync(out, "utf8").trim(), 'groups=["go"]');
});

test("base không tồn tại thì chọn mọi nhóm", () => {
  const dir = fixture();
  const out = path.join(dir, "..", `all-${path.basename(dir)}.txt`);
  writeFileSync(out, "");
  const r = spawnSync(process.execPath, [script, "khong-co", "--ci"], {
    cwd: dir,
    encoding: "utf8",
    env: { ...process.env, GITHUB_OUTPUT: out },
  });
  assert.equal(r.status, 0, r.stderr);
  assert.equal(readFileSync(out, "utf8").trim(), 'groups=["scripts","contracts","go","frontend","e2e"]');
});

test("frontend ghim pnpm và script gốc không gọi corepack", () => {
  const pkg = JSON.parse(readFileSync(path.resolve(path.dirname(script), "..", "src", "frontend", "package.json"), "utf8"));
  assert.match(pkg.packageManager, /^pnpm@\d+\.\d+\.\d+$/);
  for (const [name, cmd] of Object.entries(pkg.scripts)) assert.ok(!cmd.includes("corepack"), `script ${name} gọi corepack`);
});
