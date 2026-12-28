import test from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { checkBreaking, checkEvents, gitShowKnown } from "../contracts.mjs";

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

/**
 * developRepo tạo thư mục tạm có `files` (đường dẫn tương đối -> nội dung),
 * commit một lần và đặt ref `origin/develop` trỏ vào commit đó.
 * Trả thư mục gốc để test sửa tiếp phía hiện tại.
 * @param {Record<string, string>} files
 * @returns {string}
 */
function developRepo(files) {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-"));
  for (const [rel, content] of Object.entries(files)) {
    const file = path.join(root, rel);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, content);
  }
  gitRun(root, ["init", "-q"]);
  gitRun(root, ["config", "user.email", "test@minibox.local"]);
  gitRun(root, ["config", "user.name", "Test"]);
  gitRun(root, ["add", "."]);
  gitRun(root, ["commit", "-q", "-m", "base"]);
  gitRun(root, ["update-ref", "refs/remotes/origin/develop", "HEAD"]);
  return root;
}

const FILE = "identity.AccountRegistered.v1.schema.json";
const EVENTS = `contracts/events/${FILE}`;
function baseSchema(extra = {}) {
  return JSON.stringify({
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string" }, kind: { type: "string" } },
    additionalProperties: false,
    ...extra,
  });
}

test("checkEvents báo khi xóa trường khỏi schema trên develop", async () => {
  const base = JSON.parse(baseSchema());
  const root = developRepo({ [EVENTS]: JSON.stringify(base) });
  const head = JSON.parse(JSON.stringify(base));
  delete head.properties.kind;
  writeFileSync(path.join(root, EVENTS), JSON.stringify(head));
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(FILE), problems[0]);
  assert.ok(problems[0].includes("properties.kind"), problems[0]);
});

test("checkEvents báo khi xóa cả tệp trên develop", async () => {
  const root = developRepo({ [EVENTS]: baseSchema() });
  rmSync(path.join(root, EVENTS));
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(FILE), problems[0]);
});

test("checkEvents báo khi JSON hiện tại hỏng", async () => {
  const root = developRepo({ [EVENTS]: baseSchema() });
  writeFileSync(path.join(root, EVENTS), "{ không phải JSON");
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(FILE), problems[0]);
  assert.ok(problems[0].includes("JSON không hợp lệ"), problems[0]);
});

test("checkEvents báo khi JSON ở develop hỏng", async () => {
  const root = developRepo({ [EVENTS]: "{ hỏng ở develop" });
  const problems = await checkEvents(root);
  assert.equal(problems.length, 1, problems.join("\n"));
  assert.ok(problems[0].includes(FILE), problems[0]);
  assert.ok(problems[0].includes("JSON ở develop không hợp lệ"), problems[0]);
});

test("contracts.mjs hỏi ref bằng refs/remotes/origin/develop mà không dùng ^", async () => {
  const src = readFileSync(new URL("../contracts.mjs", import.meta.url), "utf8");
  assert.ok(src.includes('"refs/remotes/origin/develop"'), "phải hỏi ref bằng refs/remotes/origin/develop");
  assert.ok(src.includes("cmd.exe"), "comment phải nêu lý do tránh ^");
  assert.ok(!src.includes("origin/develop^{commit}"), 'không dùng ^ vì cmd.exe trên Windows nuốt ký tự này');
});

test("checkEvents không báo khi thiếu thư mục events", async () => {
  const root = developRepo({ "README.md": "x\n" });
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents đạt khi develop chưa có thư mục events", async () => {
  const root = developRepo({ "README.md": "x\n" });
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  writeFileSync(
    path.join(root, EVENTS),
    JSON.stringify({ type: "object", properties: { accountId: { type: "string" } } }),
  );
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents đạt khi chỉ đổi mô tả", async () => {
  const base = {
    title: "identity.AccountRegistered.v1",
    description: "Mô tả cũ.",
    type: "object",
    required: ["accountId"],
    properties: { accountId: { type: "string", description: "Cũ." } },
    additionalProperties: false,
  };
  const root = developRepo({ [EVENTS]: JSON.stringify(base) });
  const head = JSON.parse(JSON.stringify(base));
  head.description = "Mô tả mới.";
  head.properties.accountId.description = "Mới.";
  writeFileSync(path.join(root, EVENTS), JSON.stringify(head));
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents báo lỗi khi không có origin/develop", async () => {
  const root = mkdtempSync(path.join(tmpdir(), "contracts-events-noref-"));
  mkdirSync(path.join(root, "contracts", "events"), { recursive: true });
  writeFileSync(path.join(root, EVENTS), baseSchema());
  gitRun(root, ["init", "-q"]);
  await assert.rejects(checkEvents(root), /git ls-tree origin\/develop thất bại/);
});

test("gitShowKnown quăng lỗi khi file đã biết mà git show lỗi", async () => {
  const root = developRepo({ "README.md": "x\n" });
  await assert.rejects(gitShowKnown(EVENTS, root, true), /git show origin\/develop:contracts\/events\/identity\.AccountRegistered\.v1\.schema\.json thất bại/);
});

test("gitShowKnown trả null khi file chưa biết và git show lỗi", async () => {
  const root = developRepo({ "README.md": "x\n" });
  assert.equal(await gitShowKnown(EVENTS, root, false), null);
});

test("checkEvents bỏ qua thư mục con ở phía develop", async () => {
  const root = developRepo({
    [EVENTS]: baseSchema(),
    "contracts/events/sub/inner.schema.json": "{ hỏng",
  });
  assert.deepEqual(await checkEvents(root), []);
});

test("checkEvents bỏ qua thư mục con ở phía hiện tại", async () => {
  const root = developRepo({ [EVENTS]: baseSchema() });
  const sub = path.join(root, "contracts", "events", "sub");
  mkdirSync(sub, { recursive: true });
  writeFileSync(path.join(sub, "inner.schema.json"), "{ hỏng");
  assert.deepEqual(await checkEvents(root), []);
});
