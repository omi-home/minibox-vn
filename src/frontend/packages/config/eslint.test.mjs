import assert from "node:assert/strict";
import { test } from "node:test";
import { ESLint } from "eslint";
import config from "./eslint.mjs";

const eslint = new ESLint({ overrideConfigFile: true, overrideConfig: config });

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
