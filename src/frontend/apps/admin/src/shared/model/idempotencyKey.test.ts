import { expect, test } from "vitest";
import { createIdempotencyKeys } from "./idempotencyKey";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

const STAFF = { displayName: "Ánh", roles: ["warehouse", "farm"] };
const OTHER_STAFF = { displayName: "Đức", roles: ["warehouse", "farm"] };

test("khóa là UUID dạng v4", () => {
  const keys = createIdempotencyKeys();
  expect(keys.keyFor(STAFF)).toMatch(UUID);
});

test("cùng nội dung trước khi settle trả cùng một khóa", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  expect(keys.keyFor({ displayName: "Ánh", roles: ["warehouse", "farm"] })).toBe(first);
});

test("nội dung khác sinh khóa khác", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  const second = keys.keyFor(OTHER_STAFF);
  expect(second).toMatch(UUID);
  expect(second).not.toBe(first);
});

test("hai bộ khóa độc lập không dùng chung khóa", () => {
  const a = createIdempotencyKeys();
  const b = createIdempotencyKeys();
  expect(a.keyFor(STAFF)).not.toBe(b.keyFor(STAFF));
});

test("settle ok bỏ khóa, lần gọi sau sinh khóa mới", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  keys.settle({ ok: true });
  expect(keys.keyFor(STAFF)).not.toBe(first);
});

test("settle với idempotency_result_withheld bỏ khóa", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  keys.settle({ ok: false, code: "idempotency_result_withheld" });
  expect(keys.keyFor(STAFF)).not.toBe(first);
});

test("settle với idempotency_key_reused bỏ khóa", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  keys.settle({ ok: false, code: "idempotency_key_reused" });
  expect(keys.keyFor(STAFF)).not.toBe(first);
});

test("settle với idempotency_in_progress giữ khóa", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  keys.settle({ ok: false, code: "idempotency_in_progress" });
  expect(keys.keyFor(STAFF)).toBe(first);
});

test("settle với mã khác hoặc không có mã giữ khóa", () => {
  const keys = createIdempotencyKeys();
  const first = keys.keyFor(STAFF);
  keys.settle({ ok: false, code: "invalid_request" });
  expect(keys.keyFor(STAFF)).toBe(first);
  keys.settle({ ok: false });
  expect(keys.keyFor(STAFF)).toBe(first);
});
