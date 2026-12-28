import test from "node:test";
import assert from "node:assert/strict";
import { groupsFor } from "../lib/groups.mjs";

test("groupsFor chọn nhóm theo đường dẫn", () => {
  assert.deepEqual(groupsFor(["src/backend/pkg/a.go"]), ["go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["contracts/openapi/identity.yaml"]), ["contracts", "go", "rabbitmq", "frontend", "e2e"]);
  assert.deepEqual(groupsFor(["README.md"]), []);
  assert.deepEqual(groupsFor(["docs/design/x.md"]), []);
  assert.deepEqual(groupsFor([".github/workflows/ci.yml"]), ["scripts", "contracts", "go", "rabbitmq", "frontend", "e2e"]);
  assert.deepEqual(groupsFor([]), []);
});

test("groupsFor gộp nhóm theo thứ tự cố định", () => {
  assert.deepEqual(groupsFor(["src/frontend/e2e/a.spec.ts"]), ["frontend", "e2e"]);
  assert.deepEqual(groupsFor(["src/frontend/package.json"]), ["scripts", "frontend", "e2e"]);
  assert.deepEqual(groupsFor(["src/frontend/apps/admin/a.ts"]), ["frontend", "e2e"]);
  assert.deepEqual(groupsFor(["src/frontend/pnpm-workspace.yaml"]), ["frontend", "e2e"]);
  assert.deepEqual(groupsFor(["deploy/x.yml", "scripts/a.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["database/a.sql"]), ["go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["src\\backend\\a.go"]), ["go", "rabbitmq", "e2e"]);
});

test("scripts liên quan E2E chọn thêm e2e; script thường chỉ chọn scripts", () => {
  assert.deepEqual(groupsFor(["scripts/e2e.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/dev.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/images.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/lib/run.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/check.mjs"]), ["scripts"]);
  assert.deepEqual(groupsFor(["scripts/tests/e2e.test.mjs"]), ["scripts"]);
});

test("scripts chạy lint/test Go chọn thêm go và rabbitmq", () => {
  assert.deepEqual(groupsFor(["scripts/lib/goLint.mjs"]), ["scripts", "go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/lib/goTestOutput.mjs"]), ["scripts", "go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/lib/goCoverage.mjs"]), ["scripts", "go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/test.mjs"]), ["scripts", "go", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/lib/rabbitmqTests.mjs"]), ["scripts", "rabbitmq", "e2e"]);
  assert.deepEqual(groupsFor(["scripts/lib/testContainers.mjs"]), ["scripts", "rabbitmq", "e2e"]);
});
