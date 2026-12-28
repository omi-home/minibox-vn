import assert from "node:assert/strict";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { ESLint } from "eslint";
import config from "./eslint.mjs";

/** Thư mục gốc của gói này, để đường dẫn test không phụ thuộc cwd khi chạy test. */
const here = path.dirname(fileURLToPath(import.meta.url));

const eslint = new ESLint({ cwd: here, overrideConfigFile: true, overrideConfig: config });

async function lint(code) {
  const [result] = await eslint.lintText(code, { filePath: "sample.ts" });
  return result.messages.map((m) => m.ruleId);
}

test("export thiếu TSDoc bị báo", async () => {
  const rules = await lint("export function add(a: number, b: number): number { return a + b; }\n");
  assert.ok(rules.includes("jsdoc/require-jsdoc"), rules.join());
});

test("@param sai cú pháp bị báo", async () => {
  const rules = await lint("/**\n * Cộng hai số.\n * @param {a} số thứ nhất\n */\nexport function add(a: number): number { return a; }\n");
  assert.ok(rules.includes("tsdoc/syntax"), rules.join());
});

test("file hợp lệ không có lỗi", async () => {
  const rules = await lint("/**\n * Cộng hai số.\n *\n * @param a - số thứ nhất\n * @param b - số thứ hai\n * @returns tổng\n */\nexport function add(a: number, b: number): number {\n  return a + b;\n}\n");
  assert.deepEqual(rules, []);
});

test("bỏ qua thư mục và file sinh của Next", async () => {
  // Instance riêng đặt cwd tại gói: ignores khớp với đường dẫn tuyệt đối dưới gói.
  const local = new ESLint({ cwd: here, overrideConfigFile: true, overrideConfig: config });
  for (const rel of [".next/sample.ts", "next-env.d.ts"]) {
    const filePath = path.join(here, rel);
    assert.equal(await local.isPathIgnored(filePath), true, `${filePath} phải được bỏ qua`);
  }
});
