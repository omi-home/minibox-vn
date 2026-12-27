import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { prepareGoCoverage } from "../lib/goCoverage.mjs";

// Thư mục tạm có dấu tiếng Việt và khoảng trắng trong tên.
const tmp = () => mkdtempSync(path.join(os.tmpdir(), "Kiểm thử coverage "));

test("prepareGoCoverage tạo coverage/ khi chưa có và trả đường dẫn tuyệt đối của go.out", () => {
  const root = tmp();
  const file = prepareGoCoverage(root);
  assert.equal(file, path.join(root, "coverage", "go.out"));
  assert.ok(path.isAbsolute(file));
  assert.ok(existsSync(path.join(root, "coverage")));
  assert.equal(existsSync(file), false);
});

test("prepareGoCoverage xóa go.out cũ và giữ nguyên file khác trong coverage/", () => {
  const root = tmp();
  mkdirSync(path.join(root, "coverage"));
  writeFileSync(path.join(root, "coverage", "go.out"), "mode: set\nold\n");
  writeFileSync(path.join(root, "coverage", "ghi chú.txt"), "giữ nguyên");

  const file = prepareGoCoverage(root);

  assert.equal(existsSync(file), false);
  assert.equal(readFileSync(path.join(root, "coverage", "ghi chú.txt"), "utf8"), "giữ nguyên");
});
