import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { stackUp, stackDown, reset, main } from "../dev.mjs";
import { ensureDevSecrets } from "../lib/devSecrets.mjs";

const tmp = () => mkdtemp(path.join(os.tmpdir(), "dev-"));
const options = async () => ({ project: "minibox-x", ports: { admin: 4101, postgres: 6433 }, secretsDir: await tmp() });

/** fakeDeps ghi lại từng bước; `fail` chọn bước trả mã lỗi. */
function fakeDeps(fail = () => false) {
  const steps = [];
  const deps = {
    ensureSecrets: async (dir) => (await ensureDevSecrets(dir), void steps.push("secrets")),
    bootstrap: async () => void steps.push("bootstrap"),
    run: async (cmd, args, opts) => {
      const step =
        args.includes("logs") ? "logs"
        : args.includes("--migrate") ? "migrate"
        : args.includes("database-postgres") ? "postgres"
        : args.includes("up") ? "rest"
        : args.join(" ");
      steps.push(step);
      deps.calls.push({ cmd, args, opts });
      return fail(step) ? 1 : 0;
    },
    calls: [],
    log: () => {},
  };
  return { steps, deps };
}

test("stackUp: secret → PostgreSQL → bootstrap → migrate → phần còn lại", async () => {
  const { steps, deps } = fakeDeps();
  await stackUp(await options(), deps);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "rest"]);
});

test("stackUp nhắm đúng project, cổng và chờ khỏe tối đa 3 phút", async () => {
  const { deps } = fakeDeps();
  const opts = await options();
  await stackUp(opts, deps);
  for (const { cmd, args, opts: o } of deps.calls) {
    assert.equal(cmd, "docker");
    assert.deepEqual(args.slice(0, 3), ["compose", "-p", "minibox-x"]);
    assert.equal(o.env.ADMIN_PORT, "4101");
    assert.equal(o.env.POSTGRES_PORT, "6433");
    assert.equal(o.env.SECRETS_DIR, opts.secretsDir);
  }
  for (const c of deps.calls.filter((c) => c.args.includes("up"))) {
    assert.ok(c.args.includes("--wait"));
    assert.equal(c.args[c.args.indexOf("--wait-timeout") + 1], "180");
  }
});

test("mật khẩu migrator không nằm trong tham số dòng lệnh", async () => {
  const { deps } = fakeDeps();
  await stackUp(await options(), deps);
  const m = deps.calls.find((c) => c.args.includes("--migrate"));
  assert.ok(m.args.includes("MINIBOX_MIGRATOR_CONNECTION"));
  assert.ok(!m.args.join(" ").includes("postgres://"));
  assert.match(m.opts.env.MINIBOX_MIGRATOR_CONNECTION, /^postgres:\/\/identity_migrator:[A-Za-z0-9_-]{43}@database-postgres:5432\/minibox$/);
});

test("migrate lỗi thì dừng, in log và không dựng phần còn lại", async () => {
  const { steps, deps } = fakeDeps((s) => s === "migrate");
  await assert.rejects(stackUp(await options(), deps), /migrate/);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "logs"]);
});

test("chưa khỏe sau thời hạn thì in log và báo lỗi", async () => {
  const { steps, deps } = fakeDeps((s) => s === "rest");
  await assert.rejects(stackUp(await options(), deps), /3 phút/);
  assert.equal(steps.at(-1), "logs");
});

test("stackDown chỉ xóa volume khi được yêu cầu", async () => {
  for (const volumes of [false, true]) {
    const { deps } = fakeDeps();
    await stackDown({ project: "minibox-x", volumes }, deps);
    const { args } = deps.calls[0];
    assert.deepEqual(args.slice(0, 4), ["compose", "-p", "minibox-x", "down"]);
    assert.equal(args.includes("--volumes"), volumes);
  }
});

test("reset không có --yes thì hỏi; trả lời khác có thì không xóa", async () => {
  const { deps } = fakeDeps();
  const asked = [];
  const ok = await reset([], { ...deps, ask: async (q) => (asked.push(q), "không") });
  assert.equal(ok, false);
  assert.equal(asked.length, 1);
  assert.match(asked[0], /minibox-vn-dev/);
  assert.equal(deps.calls.length, 0);
});

test("reset chỉ nhắm project minibox-vn-dev", async () => {
  const { deps } = fakeDeps();
  let asked = false;
  await reset(["--yes", "-p", "minibox-e2e", "--project", "khac"], { ...deps, ask: async () => ((asked = true), "y") });
  assert.equal(asked, false);
  assert.deepEqual(deps.calls.map((c) => c.args.slice(0, 4)), [["compose", "-p", "minibox-vn-dev", "down"]]);
  assert.ok(deps.calls[0].args.includes("--volumes"));
});

test("reset được xác nhận thì xóa volume của minibox-vn-dev", async () => {
  const { deps } = fakeDeps();
  assert.equal(await reset([], { ...deps, ask: async () => "y" }), true);
  assert.deepEqual(deps.calls[0].args.slice(0, 3), ["compose", "-p", "minibox-vn-dev"]);
});

test("lệnh lạ hoặc create-owner thiếu email trả mã 2", async () => {
  const { deps } = fakeDeps();
  assert.equal(await main(["lam-gi"], deps), 2);
  assert.equal(await main(["create-owner"], deps), 2);
  assert.equal(deps.calls.length, 0);
});

test("create-owner gọi identity --create-owner trong project minibox-vn-dev", async () => {
  const { deps } = fakeDeps();
  assert.equal(await main(["create-owner", "chu@minibox.vn"], deps), 0);
  const { args } = deps.calls[0];
  assert.deepEqual(args.slice(0, 3), ["compose", "-p", "minibox-vn-dev"]);
  assert.ok(args.includes("identity"));
  assert.deepEqual(args.slice(-3), ["--create-owner", "--email", "chu@minibox.vn"]);
});

test("reset không bao giờ nhắm project minibox-dev của repo cũ", async () => {
  for (const argv of [["--yes"], ["--yes", "-p", "minibox-dev"], ["--yes", "--project", "minibox-dev"]]) {
    const { deps } = fakeDeps();
    await reset(argv, { ...deps, ask: async () => "y" });
    for (const { args } of deps.calls) {
      assert.equal(args[args.indexOf("-p") + 1], "minibox-vn-dev");
      assert.ok(!args.includes("minibox-dev"));
    }
  }
});
