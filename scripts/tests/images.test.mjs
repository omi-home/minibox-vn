import test from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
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

test("repo thật vẫn ra đúng ba image, cùng thứ tự cũ", () => {
  assert.deepEqual(imageList(), [
    { name: "minibox/identity", dockerfile: "src/backend/Dockerfile", args: { CMD: "services/identity/cmd/identity" } },
    { name: "minibox/bff-admin", dockerfile: "src/backend/Dockerfile", args: { CMD: "bff/admin/cmd/bff-admin" } },
    { name: "minibox/admin", dockerfile: "src/frontend/Dockerfile", args: {} },
  ]);
});

/** Dựng một cây gốc tạm có các đường dẫn `<rel>` là file (nội dung tùy ý) và dọn khi test xong. */
function tempRoot(t, rels) {
  const dir = mkdtempSync(path.join(tmpdir(), "minibox-images-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const rel of rels) {
    const f = path.join(dir, rel);
    mkdirSync(path.dirname(f), { recursive: true });
    writeFileSync(f, "package main\n");
  }
  return dir;
}

test("thêm services/stock_item/cmd/stock_item/main.go → có minibox/stock-item với CMD đúng", (t) => {
  const dir = tempRoot(t, ["src/backend/services/stock_item/cmd/stock_item/main.go"]);
  const img = imageList(dir).find((i) => i.name === "minibox/stock-item");
  assert.deepEqual(img, {
    name: "minibox/stock-item",
    dockerfile: "src/backend/Dockerfile",
    args: { CMD: "services/stock_item/cmd/stock_item" },
  });
});

test("service chưa có main.go → bỏ qua", (t) => {
  const dir = tempRoot(t, [
    "src/backend/services/identity/cmd/identity/main.go",
    "src/backend/services/noapp/internal/domain/doc.go",
    "src/backend/services/stock_item/cmd/other/main.go",
  ]);
  assert.deepEqual(
    imageList(dir).map((i) => i.name),
    ["minibox/identity", "minibox/bff-admin", "minibox/admin"],
  );
});

test("gốc không có thư mục services vẫn ra bff-admin và admin", (t) => {
  const dir = tempRoot(t, []);
  assert.deepEqual(
    imageList(dir).map((i) => i.name),
    ["minibox/bff-admin", "minibox/admin"],
  );
});

test("nhiều service thì xếp tên thứ tự chữ, đứng trước bff-admin", (t) => {
  const dir = tempRoot(t, [
    "src/backend/services/stock_item/cmd/stock_item/main.go",
    "src/backend/services/identity/cmd/identity/main.go",
    "src/backend/services/demo/cmd/demo/main.go",
  ]);
  assert.deepEqual(
    imageList(dir).map((i) => i.name),
    ["minibox/demo", "minibox/identity", "minibox/stock-item", "minibox/bff-admin", "minibox/admin"],
  );
});

test("templates/service có main.go cũng không tạo image", (t) => {
  const dir = tempRoot(t, [
    "src/backend/services/identity/cmd/identity/main.go",
    "src/backend/templates/service/cmd/sample/main.go",
    "src/backend/templates/service/cmd/service/main.go",
  ]);
  assert.deepEqual(
    imageList(dir).map((i) => i.name),
    ["minibox/identity", "minibox/bff-admin", "minibox/admin"],
  );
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
