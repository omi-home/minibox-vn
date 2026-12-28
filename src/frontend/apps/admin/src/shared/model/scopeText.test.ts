import { expect, test } from "vitest";
import { messages } from "./messages";
import { scopeText } from "./scopeText";

test("nối mã farm rồi mã kho bằng dấu phẩy", () => {
  expect(scopeText({ farms: ["farm-01"], warehouses: ["kho-hn", "kho-hcm"] })).toBe("farm-01, kho-hn, kho-hcm");
});

test("chỉ có kho thì chỉ nối các kho", () => {
  expect(scopeText({ farms: [], warehouses: ["kho-hn", "kho-hcm"] })).toBe("kho-hn, kho-hcm");
});

test("cả farm và kho đều rỗng thì là câu toàn hệ thống", () => {
  expect(scopeText({ farms: [], warehouses: [] })).toBe(messages.assignment.scopeAll);
});
