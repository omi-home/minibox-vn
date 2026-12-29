import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { DEV, stackUp, stackDown, reset, main, imageTag } from "../dev.mjs";
import { ensureDevSecrets } from "../lib/devSecrets.mjs";

const tmp = () => mkdtemp(path.join(os.tmpdir(), "dev-"));
const options = async () => ({ project: "minibox-x", ports: { admin: 4101, postgres: 6433, rabbitmq: 6673, rabbitmqManagement: 16673 }, secretsDir: await tmp() });

/** fakeDeps ghi lại từng bước; `fail` chọn bước trả mã lỗi. */
function fakeDeps(fail = () => false) {
  const steps = [];
  const deps = {
    ensureSecrets: async (dir) => (await ensureDevSecrets(dir), void steps.push("secrets")),
    bootstrapExec: async (args) => (steps.push("bootstrap"), deps.psql.push(args), 0),
    psql: [],
    provisionRabbitmq: async (...a) => {
      steps.push("provision");
      deps.provisionCalls.push(a);
      return fail("provision") ? Promise.reject(new Error("provision thất bại")) : undefined;
    },
    provisionCalls: [],
    run: async (cmd, args, opts) => {
      const step =
        args.includes("logs") ? "logs"
        : args.includes("--migrate") ? "migrate"
        : args.includes("database-postgres") ? "postgres"
        : args.includes("infra-rabbitmq") ? "rabbitmq"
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

test("stackUp: secret → PostgreSQL → bootstrap → migrate → RabbitMQ → provision → phần còn lại", async () => {
  const { steps, deps } = fakeDeps();
  await stackUp(await options(), deps);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "rabbitmq", "provision", "rest"]);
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
    assert.equal(o.env.RABBITMQ_PORT, "6673");
    assert.equal(o.env.RABBITMQ_MANAGEMENT_PORT, "16673");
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

test("stackUp: thứ tự bước là secrets, postgres, bootstrap, migrate, rabbitmq, provision, rest", async () => {
  const { steps, deps } = fakeDeps();
  await stackUp(await options(), deps);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "rabbitmq", "provision", "rest"]);
});

test("provision lỗi thì in log và dừng trước rest", async () => {
  const { steps, deps } = fakeDeps((s) => s === "provision");
  await assert.rejects(stackUp(await options(), deps), /provision thất bại/);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "rabbitmq", "provision", "logs"]);
});

test("RabbitMQ chưa khỏe thì in log, báo lỗi và dừng trước rest (không provision)", async () => {
  const { steps, deps } = fakeDeps((s) => s === "rabbitmq");
  await assert.rejects(stackUp(await options(), deps), /RabbitMQ chưa khỏe/);
  assert.deepEqual(steps, ["secrets", "postgres", "bootstrap", "migrate", "rabbitmq", "logs"]);
});

test("provisionRabbitmq được gọi với container của project và thư mục secret", async () => {
  const { deps } = fakeDeps();
  const opts = await options();
  await stackUp(opts, deps);
  assert.equal(deps.provisionCalls.length, 1);
  assert.equal(deps.provisionCalls[0][0], "minibox-x-infra-rabbitmq");
  assert.equal(deps.provisionCalls[0][1], opts.secretsDir);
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
    assert.deepEqual(args.slice(0, 3), ["compose", "-p", "minibox-x"]);
    assert.ok(args.includes("down"));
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
  assert.equal(deps.calls.length, 1);
  assert.deepEqual(deps.calls[0].args.slice(0, 3), ["compose", "-p", "minibox-vn-dev"]);
  assert.ok(deps.calls[0].args.includes("down"));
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

/** composeFileArgs trả các đường dẫn đi sau cờ `-f`. */
const composeFileArgs = (args) => args.flatMap((a, i) => (args[i - 1] === "-f" ? [a] : []));

test("down, reset và create-owner truyền file compose tuyệt đối và env của stack", async () => {
  const runs = [
    (deps) => stackDown({ project: "minibox-x", volumes: false }, deps),
    (deps) => reset(["--yes"], deps),
    (deps) => main(["down"], deps),
    (deps) => main(["create-owner", "chu@minibox.vn"], deps),
  ];
  for (const go of runs) {
    const { deps } = fakeDeps();
    await go(deps);
    const { args, opts } = deps.calls[0];
    const files = composeFileArgs(args);
    assert.equal(files.length, 2);
    assert.ok(files.every((f) => path.isAbsolute(f)));
    assert.match(files[0], /deploy[\\/]compose\.yaml$/);
    assert.match(files[1], /deploy[\\/]dev[\\/]compose\.yaml$/);
    assert.ok(args.indexOf("-f") < args.indexOf(args.includes("down") ? "down" : "exec"));
    assert.ok(opts.env.SECRETS_DIR && opts.env.ADMIN_PORT && opts.env.POSTGRES_PORT && opts.env.RABBITMQ_PORT && opts.env.RABBITMQ_MANAGEMENT_PORT && opts.env.COMPOSE_PROJECT_NAME);
  }
});

test("imageTag: shell trước, rồi deploy/dev/.env, mặc định latest", () => {
  assert.equal(imageTag({ MINIBOX_TAG: "shell" }, "MINIBOX_TAG=file\n"), "shell");
  assert.equal(imageTag({}, "# x\nJWT_ISSUER=a\nMINIBOX_TAG=file\n"), "file");
  assert.equal(imageTag({}, "MINIBOX_TAG = \"quoted\"\r\n"), "quoted");
  assert.equal(imageTag({ MINIBOX_TAG: "" }, ""), "latest");
  assert.equal(imageTag({}, "# MINIBOX_TAG=khong\n"), "latest");
});

test("imageTag bỏ comment nội dòng sau giá trị không quote, như Compose; giá trị quote giữ nguyên", () => {
  assert.equal(imageTag({}, "MINIBOX_TAG=v2  # note\n"), "v2");
  assert.equal(imageTag({}, "MINIBOX_TAG=v2 #note\n"), "v2");
  assert.equal(imageTag({}, "MINIBOX_TAG='v2 #kept'\n"), "v2 #kept");
  assert.equal(imageTag({}, "MINIBOX_TAG=v2\n"), "v2");
  assert.equal(imageTag({}, 'MINIBOX_TAG="v2" # note\n'), "v2");
  assert.equal(imageTag({}, "MINIBOX_TAG='v2' # note\n"), "v2");
});

test("up dựng image đúng tag mà stack chạy", async () => {
  const saved = process.env.MINIBOX_TAG;
  process.env.MINIBOX_TAG = "thu-1";
  try {
    const { deps } = fakeDeps();
    assert.equal(await main(["up"], { ...deps, stack: await options() }), 0);
    const [build, ...compose] = deps.calls;
    assert.equal(build.cmd, process.execPath);
    assert.match(build.args[0], /images\.mjs$/);
    assert.deepEqual(build.args.slice(1), ["--tag", "thu-1"]);
    assert.ok(compose.length > 0);
    for (const c of compose) assert.equal(c.opts.env.MINIBOX_TAG, "thu-1");
  } finally {
    if (saved === undefined) delete process.env.MINIBOX_TAG;
    else process.env.MINIBOX_TAG = saved;
  }
});

test("compose.yaml khai MFA_ENCRYPTION_KEY cho identity", async () => {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  const compose = await readFile(path.join(root, "deploy", "compose.yaml"), "utf8");
  const lines = compose.split("\n");
  const identityAt = lines.findIndex((l) => /^  identity:/.test(l));
  const secretsAt = lines.findIndex((l, i) => i > identityAt && /^    secrets:/.test(l));
  const nextServiceAt = lines.findIndex((l, i) => i > secretsAt && /^  [a-z-]+:/.test(l));
  const identitySecrets = lines.slice(secretsAt, nextServiceAt === -1 ? undefined : nextServiceAt).join("\n");
  assert.match(identitySecrets, /MFA_ENCRYPTION_KEY/);
  assert.match(compose, /^  MFA_ENCRYPTION_KEY:\n    file: \$\{SECRETS_DIR:\?\}\/MFA_ENCRYPTION_KEY$/m);
});

test("bootstrap nhắm container PostgreSQL của project", async () => {
  const { deps } = fakeDeps();
  await stackUp(await options(), deps);
  assert.equal(deps.psql.length, 1);
  assert.ok(deps.psql[0].includes("minibox-x-database-postgres"));
});

test("log của lệnh up khi giữ nguyên không chứa mật khẩu RabbitMQ", async () => {
  const { deps } = fakeDeps();
  const opts = await options();
  await stackUp(opts, deps);
  const text = JSON.stringify(deps.calls.map((c) => c.args));
  // Không có file secret thật ở đây; ít nhất args không chứa chuỗi amqp://.
  assert.ok(!text.includes("amqp://"));
  void opts;
});

test("compose.yaml: RabbitMQ ghim digest, user rabbitmq, healthcheck, hostname cố định, volume rabbitmq-data, secret RABBITMQ_URL gắn identity, identity không depends_on RabbitMQ", async () => {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  const compose = await readFile(path.join(root, "deploy", "compose.yaml"), "utf8");
  const lines = compose.split("\n");
  const start = lines.findIndex((l) => /^  infra-rabbitmq:/.test(l));
  assert.ok(start >= 0, "thiếu service infra-rabbitmq");
  const end = lines.findIndex((l, i) => i > start && /^  [a-z-]+:/.test(l));
  const block = lines.slice(start, end === -1 ? undefined : end).join("\n");
  assert.match(block, /image:\s*rabbitmq:4-management-alpine@sha256:[0-9a-f]{64}/);
  assert.match(block, /container_name:\s*\$\{COMPOSE_PROJECT_NAME:\?\}-infra-rabbitmq/);
  assert.match(block, /hostname:\s*infra-rabbitmq/);
  assert.match(block, /user:\s*rabbitmq/);
  assert.match(block, /rabbitmq-data:\/var\/lib\/rabbitmq/);
  assert.match(block, /rabbitmq-diagnostics", "-q", "check_port_connectivity/);
  assert.match(compose, /^volumes:\n(?:.*\n)*?  rabbitmq-data:/m);
  // identity nhận secret RABBITMQ_URL.
  const idStart = lines.findIndex((l) => /^  identity:/.test(l));
  assert.ok(idStart >= 0);
  const idSecretsAt = lines.findIndex((l, i) => i > idStart && /^    secrets:/.test(l));
  const idNextAt = lines.findIndex((l, i) => i > idSecretsAt && /^  [a-z-]+:/.test(l));
  const idBlock = lines.slice(idStart, idNextAt === -1 ? undefined : idNextAt).join("\n");
  assert.match(idBlock, /source:\s*identity_rabbitmq_url\n\s+target:\s*RABBITMQ_URL/);
  assert.doesNotMatch(idBlock, /infra-rabbitmq/);
  assert.match(compose, /^  identity_rabbitmq_url:\n    file: \$\{SECRETS_DIR:\?\}\/identity\.RABBITMQ_URL$/m);
});

test("dev compose: cổng RabbitMQ và quản trị chỉ mở trên 127.0.0.1 qua RABBITMQ_PORT/RABBITMQ_MANAGEMENT_PORT", async () => {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  const dev = await readFile(path.join(root, "deploy", "dev", "compose.yaml"), "utf8");
  assert.match(dev, /infra-rabbitmq:/);
  assert.match(dev, /127\.0\.0\.1:\$\{RABBITMQ_PORT:\?\}:5672/);
  assert.match(dev, /127\.0\.0\.1:\$\{RABBITMQ_MANAGEMENT_PORT:\?\}:15672/);
  assert.doesNotMatch(dev, /"(?!127\.0\.0\.1)[^"]*:\$\{RABBITMQ_PORT/);
});

test("DEV khai cổng RabbitMQ mặc định 5673/15673", () => {
  assert.equal(DEV.ports.rabbitmq, 5673);
  assert.equal(DEV.ports.rabbitmqManagement, 15673);
});

test("reset xóa cả volume rabbitmq-data (docker compose down --volumes)", async () => {
  const { deps } = fakeDeps();
  assert.equal(await reset(["--yes"], deps), true);
  const down = deps.calls.find((c) => c.args.includes("down"));
  assert.ok(down.args.includes("--volumes"));
  // volume rabbitmq-data khai trong compose.yaml nên --volumes xóa nó; kiểm ở compose test.
});

test("README ghi cổng RabbitMQ, user minibox-admin và nơi đặt mật khẩu", async () => {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  const readme = await readFile(path.join(root, "README.md"), "utf8");
  assert.match(readme, /5673/);
  assert.match(readme, /15673/);
  assert.match(readme, /minibox-admin/);
  assert.match(readme, /rabbitmq\.admin\.password|deploy\/dev\/secrets/);
});
