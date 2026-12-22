import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { imageList } from "../images.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (f) => readFileSync(path.join(root, f), "utf8");

/** Tên tầng nội bộ khai bằng `FROM ... AS <tên>` của một Dockerfile. */
function stagesOf(text) {
  return [...text.matchAll(/^FROM\s+\S+\s+AS\s+(\S+)/gim)].map((m) => m[1]);
}

const dockerfiles = [...new Set(imageList().map((i) => i.dockerfile))];

test("imageList có đủ ba image", () => {
  const names = imageList().map((i) => i.name).sort();
  assert.deepEqual(names, ["minibox/admin", "minibox/bff-admin", "minibox/identity"]);
});

test("image backend nhận CMD trỏ tới thư mục cmd có thật", () => {
  for (const i of imageList().filter((x) => x.dockerfile.includes("backend"))) {
    assert.ok(i.args.CMD, `${i.name} thiếu CMD`);
    assert.ok(read(path.join("src/backend", i.args.CMD, "main.go")), `${i.name}: không có main.go`);
  }
});

test("mọi FROM ngoài tầng nội bộ ghim @sha256", () => {
  for (const f of dockerfiles) {
    const text = read(f);
    const stages = stagesOf(text);
    const froms = [...text.matchAll(/^FROM\s+(?:--\S+\s+)?(\S+)/gim)].map((m) => m[1]);
    assert.ok(froms.length > 0, f);
    for (const ref of froms) {
      if (stages.includes(ref)) continue;
      assert.match(ref, /@sha256:[0-9a-f]{64}$/, `${f}: ${ref} chưa ghim`);
    }
  }
});

test("tầng cuối chạy bằng USER khác root", () => {
  for (const f of dockerfiles) {
    const last = read(f).split(/^FROM\s/im).pop();
    const users = [...last.matchAll(/^USER\s+(\S+)/gim)].map((m) => m[1]);
    assert.ok(users.length > 0, `${f}: tầng cuối thiếu USER`);
    const u = users.at(-1);
    assert.ok(!/^(root|0)(:|$)/.test(u), `${f}: USER ${u} là root`);
  }
});

test("Dockerfile frontend sao kê khai phụ thuộc trước khi cài, rồi mới sao nguồn", () => {
  const text = read("src/frontend/Dockerfile");
  const lines = text.split("\n").map((l) => l.trim());
  const install = lines.findIndex((l) => /pnpm\s+install\b/.test(l) && /--frozen-lockfile/.test(l));
  assert.ok(install >= 0, "Dockerfile frontend thiếu pnpm install --frozen-lockfile");
  const before = lines.slice(0, install).join("\n");
  // Manifest ở gốc workspace và của mọi package (apps/*, packages/*, e2e) phải được sao trước khi cài.
  for (const p of [
    "package.json",
    "pnpm-lock.yaml",
    "pnpm-workspace.yaml",
    "apps/admin/package.json",
    "packages/api-clients/package.json",
    "packages/config/package.json",
    "packages/ui/package.json",
    "e2e/package.json",
  ]) {
    assert.ok(before.includes(p), `thiếu sao ${p} trước khi cài`);
  }
  const copyAll = lines.findIndex((l, i) => i > install && /^COPY\s+src\/frontend\/\s+\.\/$/.test(l));
  assert.ok(copyAll > install, "thiếu COPY src/frontend/ ./ sau khi cài");
  const copyAllEarly = lines.findIndex((l) => /^COPY\s+src\/frontend\/\s+\.\/$/.test(l));
  assert.equal(copyAllEarly, copyAll, "COPY toàn bộ nguồn chỉ được chạy sau khi cài");
});

test(".dockerignore chặn file bí mật và rác", () => {
  const lines = read(".dockerignore").split("\n").map((l) => l.trim());
  for (const p of [".env*", "**/secrets", ".git", "node_modules"]) {
    assert.ok(lines.some((l) => l === p || l === `**/${p}`), `thiếu ${p}`);
  }
});
