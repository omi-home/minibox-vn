import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { rabbitmqTests } from "../lib/rabbitmqTests.mjs";

/** goJsonLine tạo một dòng output của `go test -json`. */
const goJsonLine = (action, extra = {}) =>
  JSON.stringify({ Time: "2026-01-01T00:00:00Z", Package: "minibox/pkg/rabbitmq", Action: action, ...extra }) + "\n";

/**
 * fakeRun ghi lại mọi lần gọi; docker info hỏng khi `dockerInfoFails`.
 * Trả về { run, calls, portCalls } để test kiểm đúng lệnh đã gọi.
 * @param {{dockerInfoFails?: boolean, goCode?: number, goLines?: string, port?: number, ports?: number[]}} opts
 */
function fakeRun({ dockerInfoFails = false, goCode = 0, goLines = goJsonLine("pass", { Test: "TestPublishDeliversMessage", Elapsed: 0.1 }), port, ports, runFailFor = "" } = {}) {
  const calls = [];
  let portIndex = 0;
  const run = async (cmd, args = [], opts = {}) => {
    calls.push({ cmd, args: [...args], cwd: opts.cwd, env: opts.env, onStdout: typeof opts.onStdout === "function" });
    if (cmd === "docker" && args[0] === "info") return dockerInfoFails ? 1 : 0;
    if (cmd === "docker" && args[0] === "run") { const n = args[args.indexOf("--name") + 1] ?? ""; return n === runFailFor ? 1 : 0; }
    if (cmd === "docker" && args[0] === "exec") return 0;
    if (cmd === "docker" && args[0] === "rm") return 0;
    if (cmd === "docker" && args[0] === "inspect") return 0;
    if (cmd === "go") {
      if (opts.onStdout) opts.onStdout(goLines);
      return goCode;
    }
    return 0;
  };
  const freePort = async () => {
    const value = ports ? ports[Math.min(portIndex++, ports.length - 1)] : (port ?? 49152);
    return value;
  };
  return { run, calls, freePort, portCalls: () => portIndex };
}

/** fixtureBackend dựng thư mục backend tạm với file tag rabbitmq cho trước. */
function fixtureBackend(files) {
  const dir = mkdtempSync(path.join(tmpdir(), "rabbitmq-backend-"));
  const root = path.join(dir, "src", "backend");
  for (const [rel, lines] of Object.entries(files)) {
    const file = path.join(root, rel);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, lines.join("\n") + "\n");
  }
  return root;
}

/** fakeClock: now tăng mỗi lần gọi, sleep không chờ thật. */
function fakeClock(stepMs = 1000) {
  let now = 0;
  return { now: () => (now += stepMs), sleep: async () => {} };
}

/** portsOf trả cổng theo thứ tự, gọi dư thì lặp cổng cuối. */
function portsOf(list) {
  let i = 0;
  return async () => list[Math.min(i++, list.length - 1)];
}

const RABBIT = ["//go:build rabbitmq", "", "package x", ""];
const WITH_ENV = {
  TEST_RABBITMQ_URL: "amqp://guest:guest@localhost:5672/",
  TEST_DATABASE_URL: "postgres://postgres:pw@localhost:5432/postgres?sslmode=disable",
};

async function printed(fn) {
  const saved = { error: console.error, log: console.log, write: process.stdout.write };
  let text = "";
  console.error = (...a) => (text += a.join(" ") + "\n");
  console.log = (...a) => (text += a.join(" ") + "\n");
  process.stdout.write = (s) => {
    text += s;
    return true;
  };
  try {
    return { code: await fn(), text };
  } finally {
    console.error = saved.error;
    console.log = saved.log;
    process.stdout.write = saved.write;
  }
}

test("đủ TEST_RABBITMQ_URL và TEST_DATABASE_URL thì không gọi Docker", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({});
  const code = await rabbitmqTests(backend, { run, env: { ...WITH_ENV } });
  assert.equal(code, 0);
  assert.ok(!calls.some((c) => c.cmd === "docker"), JSON.stringify(calls));
  const go = calls.find((c) => c.cmd === "go");
  assert.ok(go, "phải gọi go test");
  assert.deepEqual(go.args.slice(0, 4), ["test", "-json", "-tags", "rabbitmq"]);
  assert.ok(go.args.includes("./pkg/rabbitmq"), go.args.join(" "));
  assert.equal(go.cwd, backend);
  assert.equal(go.env.TEST_RABBITMQ_URL, WITH_ENV.TEST_RABBITMQ_URL);
  assert.equal(go.env.TEST_DATABASE_URL, WITH_ENV.TEST_DATABASE_URL);
});

test("thiếu biến thì dựng container tạm 127.0.0.1 cổng ngẫu nhiên và luôn xóa đúng container đã dựng", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({ ports: [55101, 55102] });
  const code = await rabbitmqTests(backend, { run, env: {}, freePort: portsOf([55101, 55102]), ...fakeClock() });
  assert.equal(code, 0, JSON.stringify(calls));
  const dockerRuns = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run");
  assert.equal(dockerRuns.length, 2, JSON.stringify(calls));
  const names = dockerRuns.map((c) => c.args[c.args.indexOf("--name") + 1]);
  for (const name of names) assert.ok(name.startsWith("minibox-test-"), name);
  const joined = dockerRuns.map((c) => c.args.join(" "));
  assert.ok(joined.some((s) => s.includes("127.0.0.1:") && s.includes(":5672")), joined.join(" | "));
  assert.ok(joined.some((s) => s.includes("127.0.0.1:") && s.includes(":5432")), joined.join(" | "));
  const go = calls.find((c) => c.cmd === "go");
  assert.match(go.env.TEST_RABBITMQ_URL, /^amqp:\/\/[^@]+@127\.0\.0\.1:55101\/$/);
  assert.match(go.env.TEST_DATABASE_URL, /^postgres:\/\/[^@]+@127\.0\.0\.1:55102\//);
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  assert.deepEqual([...removals].sort(), [...names].sort());
});

test("chỉ thiếu một biến thì chỉ dựng container cho biến đó", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({});
  const code = await rabbitmqTests(backend, {
    run,
    env: { TEST_RABBITMQ_URL: WITH_ENV.TEST_RABBITMQ_URL },
    freePort: portsOf([55103]),
    ...fakeClock(),
  });
  assert.equal(code, 0);
  const dockerRuns = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run");
  assert.equal(dockerRuns.length, 1, JSON.stringify(dockerRuns));
  assert.ok(dockerRuns[0].args.join(" ").includes(":5432"));
  const go = calls.find((c) => c.cmd === "go");
  assert.equal(go.env.TEST_RABBITMQ_URL, WITH_ENV.TEST_RABBITMQ_URL);
  assert.match(go.env.TEST_DATABASE_URL, /127\.0\.0\.1:\d+/);
});

test("test hỏng vẫn xóa đúng container đã dựng", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({ goCode: 1, goLines: goJsonLine("fail", { Test: "TestPublishDeliversMessage" }) });
  const code = await rabbitmqTests(backend, { run, env: {}, freePort: portsOf([55104, 55106]), ...fakeClock() });
  assert.equal(code, 1);
  const names = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run").map((c) => c.args[c.args.indexOf("--name") + 1]);
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  assert.deepEqual([...removals].sort(), [...names].sort());
});

test("Docker không chạy trả mã khác 0 kèm câu nêu lý do, không gọi go test", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({ dockerInfoFails: true });
  const { code, text } = await printed(() => rabbitmqTests(backend, { run, env: {} }));
  assert.notEqual(code, 0);
  assert.match(text, /Docker/);
  assert.ok(!calls.some((c) => c.cmd === "go"));
  assert.ok(!calls.some((c) => c.cmd === "docker" && c.args[0] === "run"));
});

test("container không sẵn sàng sau timeoutMs trả mã khác 0 nêu đúng timeoutMs và không chạy go test", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({});
  const neverExec = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "exec") return 1;
    return run(cmd, args, opts);
  };
  const { code, text } = await printed(() =>
    rabbitmqTests(backend, { run: neverExec, env: {}, freePort: portsOf([55105, 55107]), readyTimeoutMs: 3000, ...fakeClock(1000) }),
  );
  assert.notEqual(code, 0);
  assert.match(text, /3000/);
  assert.ok(!calls.some((c) => c.cmd === "go"));
});

test("docker run hỏng cho RabbitMQ trong rabbitmqTests: nêu container, go test không gọi, container trước đã dựng vẫn bị xóa", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({ runFailFor: "minibox-test-rabbitmq-55101" });
  const { code, text } = await printed(() =>
    rabbitmqTests(backend, { run, env: {}, freePort: portsOf([55101, 55102]), ...fakeClock() }),
  );
  assert.notEqual(code, 0);
  assert.match(text, /minibox-test-rabbitmq-55101/);
  assert.ok(!calls.some((c) => c.cmd === "go"), JSON.stringify(calls));
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  assert.deepEqual(removals, ["minibox-test-rabbitmq-55101"]);
});

test("docker run hỏng cho PostgreSQL trong rabbitmqTests: RabbitMQ đã dựng trước vẫn bị xóa, go test không gọi", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run, calls } = fakeRun({ runFailFor: "minibox-test-postgres-55102" });
  const { code, text } = await printed(() =>
    rabbitmqTests(backend, { run, env: {}, freePort: portsOf([55101, 55102]), ...fakeClock() }),
  );
  assert.notEqual(code, 0);
  assert.match(text, /minibox-test-postgres-55102/);
  assert.ok(!calls.some((c) => c.cmd === "go"), JSON.stringify(calls));
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  assert.ok(removals.includes("minibox-test-rabbitmq-55101"), JSON.stringify(removals));
});

test("không có test nào trả mã khác 0 kèm câu nêu lý do", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const { run } = fakeRun({ goLines: "" });
  const { code, text } = await printed(() => rabbitmqTests(backend, { run, env: { ...WITH_ENV } }));
  assert.notEqual(code, 0);
  assert.match(text, /không có test nào/);
});

test("không có file mang tag rabbitmq trả mã khác 0 kèm câu nêu lý do, không gọi go test", async () => {
  const backend = fixtureBackend({ "pkg/plain/plain.go": ["package plain"] });
  const { run, calls } = fakeRun({});
  const { code, text } = await printed(() => rabbitmqTests(backend, { run, env: { ...WITH_ENV } }));
  assert.notEqual(code, 0);
  assert.match(text, /không có test nào|không có file mang tag/);
  assert.ok(!calls.some((c) => c.cmd === "go"));
});

test("nhóm rabbitmq in tên test đạt kèm tổng số test", async () => {
  const backend = fixtureBackend({ "pkg/rabbitmq/publisher_test.go": RABBIT });
  const goLines =
    goJsonLine("pass", { Test: "TestPublishDeliversMessage", Elapsed: 0.12 }) +
    goJsonLine("pass", { Test: "TestPublishDeliversMessage/sub", Elapsed: 0.01 }) +
    goJsonLine("skip", { Test: "TestBỏQua", Elapsed: 0 }) +
    goJsonLine("pass", { Package: "minibox/pkg/rabbitmq" });
  const { run } = fakeRun({ goLines });
  const { code, text } = await printed(() => rabbitmqTests(backend, { run, env: { ...WITH_ENV } }));
  assert.equal(code, 0);
  assert.ok(text.includes("PASS minibox/pkg/rabbitmq TestPublishDeliversMessage (0.12s)\n"), text);
  assert.ok(text.includes("PASS minibox/pkg/rabbitmq TestPublishDeliversMessage/sub (0.01s)\n"), text);
  assert.ok(text.includes("SKIP minibox/pkg/rabbitmq TestBỏQua (0s)\n"), text);
  assert.ok(text.includes("rabbitmq: 2 test đã chạy\n"), text);
});

test("quét đúng //go:build rabbitmq, bỏ qua file không mang tag và tag khác", async () => {
  const backend = fixtureBackend({
    "pkg/a/a_test.go": RABBIT,
    "pkg/b/b.go": ["//go:build linux", "package b"],
    "pkg/c/c_test.go": ["package c"],
    "pkg/d/d_test.go": ["//go:build rabbitmq && linux", "package d"],
  });
  const { run, calls } = fakeRun({});
  const code = await rabbitmqTests(backend, { run, env: { ...WITH_ENV } });
  assert.equal(code, 0);
  const go = calls.find((c) => c.cmd === "go");
  assert.ok(go.args.includes("./pkg/a"), go.args.join(" "));
  assert.ok(!go.args.some((a) => a.includes("/pkg/b")), go.args.join(" "));
  assert.ok(!go.args.some((a) => a.includes("/pkg/c")), go.args.join(" "));
  assert.ok(!go.args.some((a) => a.includes("/pkg/d")), go.args.join(" "));
});
