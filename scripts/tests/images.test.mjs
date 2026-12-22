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

test(".dockerignore chặn file bí mật và rác", () => {
  const lines = read(".dockerignore").split("\n").map((l) => l.trim());
  for (const p of [".env*", "**/secrets", ".git", "node_modules"]) {
    assert.ok(lines.some((l) => l === p || l === `**/${p}`), `thiếu ${p}`);
  }
});
