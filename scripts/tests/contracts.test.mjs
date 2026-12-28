import test from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { checkBreaking, checkEvents } from "../contracts.mjs";

const dir = mkdtempSync(path.join(tmpdir(), "contracts-test-"));

function spec(name, { version = "1.0.0", required = ["a", "b"], props = ["a", "b"] } = {}) {
  const properties = props.map((p) => `                  ${p}: {type: string}`).join("\n");
  const file = path.join(dir, name);
  writeFileSync(
    file,
    `openapi: 3.1.0
info: {title: t, version: ${version}}
paths:
  /x:
    get:
      operationId: getX
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [${required.join(", ")}]
                properties:
${properties}
`,
  );
  return file;
}

test("bỏ trường response bắt buộc là thay đổi phá vỡ", async () => {
  const base = spec("base1.yaml");
  const head = spec("head1.yaml", { required: ["a"], props: ["a"] });
  assert.notEqual((await checkBreaking(base, head)).length, 0);
});

test("tăng major thì không bị chặn", async () => {
  const base = spec("base2.yaml");
  const head = spec("head2.yaml", { version: "2.0.0", required: ["a"], props: ["a"] });
  assert.deepEqual(await checkBreaking(base, head), []);
});

test("thêm trường tùy chọn không phá vỡ", async () => {
  const base = spec("base3.yaml");
  const head = spec("head3.yaml", { props: ["a", "b", "c"] });
  assert.deepEqual(await checkBreaking(base, head), []);
});

test("chưa có bản cũ thì không có gì để so", async () => {
  assert.deepEqual(await checkBreaking(null, spec("head4.yaml")), []);
});

/**
 * gitRun chạy git trong thư mục thử nghiệm và ném lỗi kèm đầu ra khi thất bại.
 * @param {string} cwd
 * @param {string[]} args
 */
function gitRun(cwd, args) {
  const r = spawnSync("git", args, { cwd, encoding: "utf8" });
  assert.equal(r.status, 0, `git ${args.join(" ")}: ${r.stderr}`);
  return r.stdout;
}

test("checkEvents báo khi xóa trường khỏi schema trên develop", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-"));
  const base = {
    title: "identity.AccountRegistered.v1",
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string" }, kind: { type: "string" } },
    additionalProperties: false,
  };
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  const file = "identity.AccountRegistered.v1.schema.json";
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(base));
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  const head = JSON.parse(JSON.stringify(base));
  delete head.properties.kind;
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(head));
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(file), problems[0]);
  assert.ok(problems[0].includes("properties.kind"), problems[0]);
});

test("checkEvents báo khi xóa cả tệp trên develop", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-del-"));
  const base = {
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string" } },
    additionalProperties: false,
  };
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  const file = "identity.AccountRegistered.v1.schema.json";
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(base));
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  const { rmSync } = await import("node:fs");
  rmSync(path.join(root, "contracts", "events", file));
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(file), problems[0]);
});

test("checkEvents báo khi JSON hiện tại hỏng", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-bad-"));
  const base = {
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string" } },
    additionalProperties: false,
  };
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  const file = "identity.AccountRegistered.v1.schema.json";
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(base));
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  writeFileSync(path.join(root, "contracts", "events", file), "{ không phải JSON");
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(file), problems[0]);
  assert.ok(problems[0].includes("JSON không hợp lệ"), problems[0]);
});

test("checkEvents báo khi JSON ở develop hỏng", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-badbase-"));
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  const file = "identity.AccountRegistered.v1.schema.json";
  writeFileSync(path.join(root, "contracts", "events", file), "{ hỏng ở develop");
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  gitRun(root, ["show", "HEAD:contracts/events/identity.AccountRegistered.v1.schema.json"]);
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(file), problems[0]);
  assert.ok(problems[0].includes("JSON ở develop không hợp lệ"), problems[0]);
});

test("checkEvents không báo khi thiếu thư mục events", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-none-"));
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  writeFileSync(path.join(root, "README.md"), "x\n");
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents đạt khi develop chưa có thư mục events", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-nogit-"));
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  writeFileSync(
    path.join(root, "contracts", "events", "identity.AccountRegistered.v1.schema.json"),
    JSON.stringify({ type: "object", properties: { accountId: { type: "string" } } }),
  );
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  // commit file tạm khác thư mục rồi bỏ file events khỏi lịch sử: develop có ref nhưng không có thư mục
  writeFileSync(path.join(root, "README.md"), "x\n");
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents đạt khi chỉ đổi mô tả", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-"));
  const base = {
    title: "identity.AccountRegistered.v1",
    description: "Mô tả cũ.",
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string", description: "Cũ." } },
    additionalProperties: false,
  };
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  const file = "identity.AccountRegistered.v1.schema.json";
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(base));
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  const head = JSON.parse(JSON.stringify(base));
  head.description = "Mô tả mới.";
  head.properties.accountId.description = "Mới.";
  writeFileSync(path.join(root, "contracts", "events", file), JSON.stringify(head));
  assert.deepEqual(await checkEvents(root), []);
});
