import test from "node:test";
import assert from "node:assert/strict";
import { groupsFor } from "../lib/groups.mjs";

test("groupsFor chọn nhóm theo đường dẫn", () => {
  assert.deepEqual(groupsFor(["src/backend/pkg/a.go"]), ["go"]);
  assert.deepEqual(groupsFor(["contracts/openapi/identity.yaml"]), ["contracts", "go", "frontend"]);
  assert.deepEqual(groupsFor(["README.md"]), []);
  assert.deepEqual(groupsFor([".github/workflows/ci.yml"]), ["scripts", "contracts", "go", "frontend", "e2e"]);
  assert.deepEqual(groupsFor([]), []);
});

test("groupsFor gộp nhóm theo thứ tự cố định", () => {
  assert.deepEqual(groupsFor(["src/frontend/e2e/a.spec.ts"]), ["e2e"]);
  assert.deepEqual(groupsFor(["src/frontend/package.json"]), ["scripts", "frontend"]);
  assert.deepEqual(groupsFor(["src/frontend/apps/admin/a.ts"]), ["frontend"]);
  assert.deepEqual(groupsFor(["deploy/x.yml", "scripts/a.mjs"]), ["scripts", "e2e"]);
  assert.deepEqual(groupsFor(["database/a.sql"]), ["go"]);
  assert.deepEqual(groupsFor(["src\\backend\\a.go"]), ["go"]);
});
