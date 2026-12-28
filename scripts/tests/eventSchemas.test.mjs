import test from "node:test";
import assert from "node:assert/strict";
import { eventSchemaProblems } from "../lib/eventSchemas.mjs";

const NAME = "identity.AccountRegistered.v1.schema.json";

function schema() {
  return {
    $schema: "https://json-schema.org/draft/2020-12/schema",
    $id: "identity.AccountRegistered.v1",
    title: "identity.AccountRegistered.v1",
    description: "Sự kiện tài khoản được đăng ký.",
    type: "object",
    required: ["accountId", "kind", "registeredAt"],
    properties: {
      accountId: { description: "Id tài khoản.", type: "string", format: "uuid" },
      kind: { description: "Loại tài khoản.", type: "string", enum: ["customer", "staff"] },
      registeredAt: { description: "Thời điểm đăng ký.", type: "string", format: "date-time" },
      name: { type: "string" },
      address: {
        type: "object",
        required: ["province"],
        properties: {
          province: { type: "string" },
          ward: { type: "string" },
        },
        additionalProperties: false,
      },
    },
    additionalProperties: false,
  };
}

function clone(v) {
  return JSON.parse(JSON.stringify(v));
}

function onlyOneProblem(problems) {
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(NAME), problems[0]);
}

test("chưa có bản cũ thì không báo lỗi", () => {
  assert.deepEqual(eventSchemaProblems(NAME, null, schema()), []);
});

test("đổi title và description ở mọi cấp thì đạt", () => {
  const head = schema();
  head.title = "Tên khác";
  head.description = "Mô tả khác.";
  head.properties.kind.description = "Loại khác.";
  head.properties.address.properties.province.description = "Tỉnh khác.";
  assert.deepEqual(eventSchemaProblems(NAME, schema(), head), []);
});

test("thêm trường không bắt buộc thì đạt", () => {
  const head = schema();
  head.properties.email = { type: "string" };
  head.properties.address.properties.district = { type: "string" };
  assert.deepEqual(eventSchemaProblems(NAME, schema(), head), []);
});

test("xóa trường báo một lỗi nêu tệp và đường dẫn trường", () => {
  const head = schema();
  delete head.properties.kind;
  head.required = head.required.filter((r) => r !== "kind");
  const problems = eventSchemaProblems(NAME, schema(), head);
  // Xóa trường cũng bỏ required của nó: kiểm riêng case xóa trường thuần ở dưới.
  assert.ok(problems.some((p) => p.includes("properties.kind")), problems.join("\n"));
  assert.ok(problems.every((p) => p.includes(NAME)));
});

test("xóa trường phụ trong lồng nhau báo đường dẫn đầy đủ", () => {
  const head = schema();
  delete head.properties.address.properties.ward;
  const problems = eventSchemaProblems(NAME, schema(), head);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(NAME), problems[0]);
  assert.ok(problems[0].includes("properties.address.properties.ward"), problems[0]);
});

test("đổi kiểu trường báo một lỗi", () => {
  const head = schema();
  head.properties.accountId.type = "integer";
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.accountId"), problems[0]);
});

test("đổi enum báo một lỗi", () => {
  const head = schema();
  head.properties.kind.enum = ["customer", "staff", "partner"];
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.kind"), problems[0]);
});

test("thêm required báo một lỗi", () => {
  const head = schema();
  head.properties.email = { type: "string" };
  head.required = [...head.required, "email"];
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.email"), problems[0]);
});

test("bớt required báo một lỗi", () => {
  const head = schema();
  head.required = head.required.filter((r) => r !== "kind");
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.kind"), problems[0]);
});

test("đổi additionalProperties báo một lỗi", () => {
  const head = schema();
  head.additionalProperties = true;
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("additionalProperties"), problems[0]);
});

test("đổi additionalProperties của trường lồng nhau báo một lỗi", () => {
  const head = schema();
  head.properties.address.additionalProperties = true;
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.address"), problems[0]);
});

test("xóa trường bắt buộc khi vẫn giữ required vẫn báo xóa trường", () => {
  const head = schema();
  delete head.properties.accountId;
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.accountId"), problems[0]);
  assert.ok(head.required.includes("accountId"), head.required.join(","));
});

test("xóa một khóa schema báo một lỗi", () => {
  const head = schema();
  delete head.properties.accountId.format;
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.accountId"), problems[0]);
  assert.ok(problems[0].includes("format"), problems[0]);
});

test("thêm một khóa schema báo một lỗi", () => {
  const head = schema();
  head.properties.name.maxLength = 50;
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.name"), problems[0]);
  assert.ok(problems[0].includes("maxLength"), problems[0]);
});

test("additionalProperties vắng mặt ở bản cũ, bản mới đặt true vẫn đạt", () => {
  const base = schema();
  delete base.additionalProperties;
  const head = clone(base);
  head.additionalProperties = true;
  assert.deepEqual(eventSchemaProblems(NAME, base, head), []);
});

test("additionalProperties vắng mặt ở bản cũ, bản mới đặt false báo lỗi", () => {
  const base = schema();
  delete base.additionalProperties;
  const head = clone(base);
  head.additionalProperties = false;
  const problems = eventSchemaProblems(NAME, base, head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("additionalProperties"), problems[0]);
});

test("xóa cả tệp báo một lỗi nêu tên tệp", () => {
  const problems = eventSchemaProblems(NAME, schema(), null);
  onlyOneProblem(problems);
});

test("tên tệp không khớp khuôn dạng báo lỗi", () => {
  const problems = eventSchemaProblems("identity.AccountRegistered.schema.json", schema(), schema());
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes("identity.AccountRegistered.schema.json"), problems[0]);
});

test("đổi format trường báo một lỗi", () => {
  const head = schema();
  head.properties.accountId.format = "email";
  const problems = eventSchemaProblems(NAME, schema(), head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.accountId"), problems[0]);
});

test("đổi pattern trường báo một lỗi", () => {
  const base = schema();
  base.properties.kind.pattern = "^c.*";
  const head = clone(base);
  head.properties.kind.pattern = "^s.*";
  const problems = eventSchemaProblems(NAME, base, head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.kind"), problems[0]);
});

test("đổi items của mảng báo một lỗi", () => {
  const head = schema();
  head.properties.tags = { type: "array", items: { type: "string" } };
  const base = clone(head);
  head.properties.tags.items.type = "integer";
  const problems = eventSchemaProblems(NAME, base, head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.tags"), problems[0]);
});

test("đổi schema thuộc tính thêm động dạng object báo một lỗi", () => {
  const base = schema();
  base.additionalProperties = { type: "string" };
  const head = clone(base);
  head.additionalProperties = { type: "integer" };
  const problems = eventSchemaProblems(NAME, base, head);
  assert.ok(problems.length >= 1, "phải báo lỗi");
  assert.ok(problems.some((p) => p.includes(NAME) && p.includes("additionalProperties")), problems.join("\n"));
});

test("đổi schema con dạng boolean báo một lỗi", () => {
  const base = schema();
  base.properties.name = true;
  const head = clone(base);
  head.properties.name = false;
  const problems = eventSchemaProblems(NAME, base, head);
  onlyOneProblem(problems);
  assert.ok(problems[0].includes("properties.name"), problems[0]);
});

test("clone không đổi tài liệu gốc", () => {
  const base = schema();
  const before = clone(base);
  eventSchemaProblems(NAME, base, schema());
  assert.deepEqual(base, before);
});
