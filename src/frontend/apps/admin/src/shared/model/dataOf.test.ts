import { expect, test } from "vitest";
import { dataOf } from "./dataOf";

test("có data thì trả đúng data", () => {
  const data = { items: ["Ánh", "Đức"] };
  expect(dataOf({ data, response: new Response() })).toBe(data);
});

test("không có data thì ném lỗi kèm mã trạng thái", () => {
  expect(() => dataOf({ response: new Response(null, { status: 503 }) })).toThrow("bff-admin trả 503");
});
