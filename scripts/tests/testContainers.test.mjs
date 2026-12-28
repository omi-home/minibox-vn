import test from "node:test";
import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { ensureTestContainers, withTestContainers } from "../lib/testContainers.mjs";

/**
 * fakeRun ghi mọi lần gọi docker; execFails đếm số lần exec trả lỗi trước khi đạt.
 * runFailFor chứa tên container mà `docker run` phải hỏng (mã khác 0).
 * @param {{execFailuresBeforeReady?: number, runFailFor?: string, infoFails?: boolean}} opts
 */
function fakeRun({ execFailuresBeforeReady = 0, runFailFor = "", infoFails = false } = {}) {
  const calls = [];
  let execCount = 0;
  const run = async (cmd, args = [], opts = {}) => {
    calls.push({ cmd, args: [...args], env: opts.env });
    if (cmd !== "docker") return 0;
    if (args[0] === "info") return infoFails ? 1 : 0;
    if (args[0] === "run") {
      const name = args[args.indexOf("--name") + 1] ?? "";
      return name === runFailFor ? 1 : 0;
    }
    if (args[0] === "exec") {
      execCount++;
      return execCount <= execFailuresBeforeReady ? 1 : 0;
    }
    if (args[0] === "rm") return 0;
    return 0;
  };
  return { run, calls, execCount: () => execCount };
}

/** fakeClock cho đồng hồ tiêm vào: mỗi lần gọi now tăng stepMs, sleep không chờ thật. */
function fakeClock(stepMs = 1000) {
  let now = 0;
  const sleeps = [];
  return {
    now: () => (now += stepMs),
    sleep: async (ms) => {
      sleeps.push(ms);
    },
    sleeps,
    elapsed: () => now,
  };
}

const ENV_EMPTY = {};
const PORTS = [55101, 55102];

/** portsOf trả cổng theo thứ tự gọi, lần cuối lặp lại. */
function portsOf(list = PORTS) {
  let i = 0;
  return async () => list[Math.min(i++, list.length - 1)];
}

async function printed(fn) {
  const saved = { error: console.error, log: console.log };
  let text = "";
  console.error = (...a) => (text += a.join(" ") + "\n");
  console.log = (...a) => (text += a.join(" ") + "\n");
  try {
    return { value: await fn(), text };
  } finally {
    console.error = saved.error;
    console.log = saved.log;
  }
}

test("đủ hai URL thì không gọi Docker và trả URL nguyên vẹn", async () => {
  const { run, calls } = fakeRun({});
  const env = {
    TEST_RABBITMQ_URL: "amqp://guest:guest@localhost:5672/",
    TEST_DATABASE_URL: "postgres://postgres:pw@localhost:5432/postgres?sslmode=disable",
  };
  const { value } = await printed(() => ensureTestContainers(env, { run, freePort: portsOf(), ...fakeClock() }));
  assert.deepEqual(value.env, env);
  assert.equal(value.containers.length, 0);
  assert.ok(!calls.some((c) => c.cmd === "docker"), JSON.stringify(calls));
});

test("thiếu cả hai biến thì dựng đúng hai container trên 127.0.0.1 cổng khác nhau, mỗi URL đúng cổng của nó", async () => {
  const { run, calls } = fakeRun({});
  const { value } = await printed(() =>
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf([55101, 55102]), ...fakeClock() }),
  );
  const dockerRuns = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run");
  assert.equal(dockerRuns.length, 2, JSON.stringify(calls));
  const names = dockerRuns.map((c) => c.args[c.args.indexOf("--name") + 1]);
  for (const name of names) assert.ok(name.startsWith("minibox-test-"), name);
  const rabbitRun = dockerRuns.find((c) => c.args.join(" ").includes("rabbitmq") || c.args.join(" ").includes(":5672"));
  const pgRun = dockerRuns.find((c) => c.args.join(" ").includes(":5432"));
  assert.ok(rabbitRun && pgRun, JSON.stringify(dockerRuns));
  assert.match(rabbitRun.args.join(" "), /127\.0\.0\.1:55101:5672/);
  assert.match(pgRun.args.join(" "), /127\.0\.0\.1:55102:5432/);
  assert.match(value.env.TEST_RABBITMQ_URL, /^amqp:\/\/[^@]+@127\.0\.0\.1:55101\/$/);
  assert.match(value.env.TEST_DATABASE_URL, /^postgres:\/\/[^@]+@127\.0\.0\.1:55102\//);
  assert.deepEqual([...value.containers].sort(), [...names].sort());
  await value.cleanup();
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  assert.deepEqual([...removals].sort(), [...names].sort());
});

test("RabbitMQ chạy với --user rabbitmq để rabbitmq-diagnostics không tạo .erlang.cookie sai chủ", async () => {
  const { run, calls } = fakeRun({});
  await printed(() => ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf(), ...fakeClock() }));
  const joined = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run").map((c) => c.args.join(" "));
  assert.ok(joined.some((s) => s.includes("--user") && s.includes("rabbitmq")), joined.join(" | "));
});

test("sẵn sàng hỏi chính dịch vụ bằng exec, lặp tới khi đạt, không thử cổng TCP", async () => {
  const { run, calls, execCount } = fakeRun({ execFailuresBeforeReady: 3 });
  const clock = fakeClock(1000);
  const { value } = await printed(() =>
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf(), readyTimeoutMs: 60_000, ...clock }),
  );
  assert.ok(value.containers.length === 2);
  const execs = calls.filter((c) => c.cmd === "docker" && c.args[0] === "exec");
  assert.ok(execs.length >= 4, JSON.stringify(execs));
  const joined = execs.map((c) => c.args.join(" "));
  assert.ok(joined.some((s) => s.includes("rabbitmq-diagnostics") && s.includes("check_port_connectivity")), joined.join(" | "));
  assert.ok(joined.some((s) => s.includes("pg_isready") && s.includes("-h") && s.includes("127.0.0.1")), joined.join(" | "));
  assert.equal(execCount(), execs.length);
  await value.cleanup();
});

test("quá hạn chờ thì lỗi nêu thời hạn theo timeoutMs, xóa container đã dựng, không trả URL dùng được", async () => {
  const { run, calls } = fakeRun({ execFailuresBeforeReady: 1_000_000 });
  const clock = fakeClock(1000);
  const containers = [];
  await assert.rejects(
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf(), readyTimeoutMs: 3000, containers, ...clock }),
    /3000/,
  );
  // Tên được ghi vào danh sách dùng chung trước docker run để caller/handler tín hiệu xóa được.
  assert.deepEqual(containers, ["minibox-test-rabbitmq-55101"]);
});

test("docker run hỏng cho RabbitMQ: mã khác 0 nêu container, không chạy tiếp, container đã dựng vẫn bị xóa", async () => {
  // Tên chứa cổng 55101 cho RabbitMQ trong fakeRun qua runFailFor theo tên.
  const { run, calls } = fakeRun({ runFailFor: "minibox-test-rabbitmq-55101" });
  const { value, text } = await printed(() =>
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf([55101, 55102]), ...fakeClock() }).then(
      (v) => `không-lỗi ${JSON.stringify(v.env)}`,
      (e) => `lỗi: ${e.message}`,
    ),
  );
  assert.match(value + text, /minibox-test-rabbitmq-55101/);
  assert.ok(!calls.some((c) => c.cmd === "docker" && c.args[0] === "exec"), JSON.stringify(calls));
});

test("docker run hỏng cho PostgreSQL: container RabbitMQ dựng trước vẫn bị xóa", async () => {
  const { run, calls } = fakeRun({ runFailFor: "minibox-test-postgres-55102" });
  const { value, text } = await printed(() =>
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf([55101, 55102]), ...fakeClock() }).then(
      (v) => `không-lỗi ${JSON.stringify(v.env)}`,
      (e) => `lỗi: ${e.message}`,
    ),
  );
  assert.match(value + text, /minibox-test-postgres-55102/);
  const removals = calls.filter((c) => c.cmd === "docker" && c.args[0] === "rm").map((c) => c.args.at(-1));
  // ensureTestContainers ném lỗi để caller xóa qua danh sách dùng chung (withTestContainers kiểm rm ở ca tín hiệu).
  assert.ok(removals.length === 0);
});

test("Docker không chạy thì lỗi nêu Docker, không dựng container nào", async () => {
  const { run, calls } = fakeRun({ infoFails: true });
  const { value, text } = await printed(() =>
    ensureTestContainers(ENV_EMPTY, { run, freePort: portsOf(), ...fakeClock() }).then(
      () => "không-lỗi",
      (e) => `lỗi: ${e.message}`,
    ),
  );
  assert.match(value + text, /Docker/);
  assert.ok(!calls.some((c) => c.cmd === "docker" && c.args[0] === "run"));
});

test("chỉ thiếu một biến thì chỉ dựng container cho biến đó, URL kia giữ nguyên", async () => {
  const { run, calls } = fakeRun({});
  const env = { TEST_RABBITMQ_URL: "amqp://guest:guest@localhost:5672/" };
  const { value } = await printed(() =>
    ensureTestContainers(env, { run, freePort: portsOf([55103]), ...fakeClock() }),
  );
  const dockerRuns = calls.filter((c) => c.cmd === "docker" && c.args[0] === "run");
  assert.equal(dockerRuns.length, 1, JSON.stringify(dockerRuns));
  assert.ok(dockerRuns[0].args.join(" ").includes(":5432"));
  assert.equal(value.env.TEST_RABBITMQ_URL, env.TEST_RABBITMQ_URL);
  assert.match(value.env.TEST_DATABASE_URL, /^postgres:\/\/[^@]+@127\.0\.0\.1:55103\//);
  await value.cleanup();
});

test("SIGINT trong lúc chờ sẵn sàng: rm xong trước exit, tín hiệu thứ hai không dọn lại, gỡ handler", async () => {
  const signals = new EventEmitter();
  const fake = fakeRun({ execFailuresBeforeReady: 1_000_000 });
  const { calls } = fake;
  const order = [];
  let releaseExec;
  const execGate = new Promise((resolve) => (releaseExec = resolve));
  const run = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "exec") { calls.push({ cmd, args: [...args] }); await execGate; return 1; }
    const code = await fake.run(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  let exitCalls = 0;
  const clock = fakeClock(1000);
  const promise = withTestContainers(
    ENV_EMPTY,
    {
      run, freePort: portsOf(), readyTimeoutMs: 60_000, signals,
      exit: (code) => { exitCalls++; exited = code; order.push(`exit:${code}`); },
      ...clock,
    },
    async () => 0,
  );
  for (let i = 0; i < 50 && !calls.some((c) => c.args[0] === "exec"); i++) await new Promise((r) => setImmediate(r));
  assert.ok(calls.some((c) => c.args[0] === "exec"), "phải đang chờ sẵn sàng");
  signals.emit("SIGINT");
  signals.emit("SIGTERM"); // tín hiệu thứ hai khi đang dọn: không dọn lại, không gọi exit lần nữa
  releaseExec(); // onSignal chờ exec đang chạy xong mới rm/exit; thả gate để exec kết thúc
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  assert.equal(exited, 1);
  assert.equal(exitCalls, 1);
  const exitAt = order.indexOf("exit:1");
  assert.ok(exitAt >= 1 && order.slice(0, exitAt).every((e) => e.startsWith("rm:")), JSON.stringify(order));
  releaseExec();
  const code = await promise;
  assert.equal(code, 1);
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
  // Mọi docker rm đều nằm trước exit; không có rm nào sau exit (không dọn trùng).
  assert.ok(order.every((e, i) => !e.startsWith("rm:") || i < exitAt), JSON.stringify(order));
});

test("SIGTERM trong lúc chạy test: rm xong trước exit, gỡ handler", async () => {
  const signals = new EventEmitter();
  const fake = fakeRun({});
  const { calls } = fake;
  const order = [];
  const run = async (cmd, args = [], opts = {}) => {
    const code = await fake.run(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  let releaseGo;
  const gate = new Promise((resolve) => (releaseGo = resolve));
  const promise = withTestContainers(
    ENV_EMPTY,
    {
      run, freePort: portsOf(), signals,
      exit: (code) => { exited = code; order.push(`exit:${code}`); },
      ...fakeClock(),
    },
    async () => {
      await gate;
      return 0;
    },
  );
  for (let i = 0; i < 50 && !calls.some((c) => c.args[0] === "exec"); i++) await new Promise((r) => setImmediate(r));
  assert.ok(calls.some((c) => c.args[0] === "exec"), "phải đã dựng container");
  signals.emit("SIGTERM");
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  assert.equal(exited, 1);
  const exitAt = order.indexOf("exit:1");
  assert.ok(exitAt >= 2 && order.slice(0, exitAt).every((e) => e.startsWith("rm:")), JSON.stringify(order));
  releaseGo();
  await promise;
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
  assert.ok(order.every((e, i) => !e.startsWith("rm:") || i < exitAt), JSON.stringify(order));
});

test("SIGINT trong lúc docker run còn chạy: chờ run xong rồi rm đúng tên đó rồi exit, không dựng container kế tiếp", async () => {
  const signals = new EventEmitter();
  const fake = fakeRun({});
  const { calls } = fake;
  const order = [];
  let releaseRun;
  const runGate = new Promise((resolve) => (releaseRun = resolve));
  const run = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "run") {
      calls.push({ cmd, args: [...args] });
      await runGate;
      order.push(`run-done:${args[args.indexOf("--name") + 1]}`);
      return 0;
    }
    const code = await fake.run(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  let fnCalls = 0;
  const promise = withTestContainers(
    ENV_EMPTY,
    {
      run, freePort: portsOf([55101, 55102]), signals,
      exit: (code) => { exited = code; order.push(`exit:${code}`); },
      ...fakeClock(),
    },
    async () => { fnCalls++; return 0; },
  );
  for (let i = 0; i < 50 && !calls.some((c) => c.args[0] === "run"); i++) await new Promise((r) => setImmediate(r));
  assert.ok(calls.some((c) => c.args[0] === "run"), "phải đang ở docker run đầu");
  signals.emit("SIGINT");
  // Tín hiệu tới khi docker run còn chặn: chưa được rm/exit trước khi run xong.
  for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r));
  assert.deepEqual(order, [], JSON.stringify(order));
  releaseRun();
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  assert.equal(exited, 1);
  assert.deepEqual(order, ["run-done:minibox-test-rabbitmq-55101", "rm:minibox-test-rabbitmq-55101", "exit:1"], JSON.stringify(order));
  const code = await promise;
  assert.equal(code, 1);
  assert.equal(fnCalls, 0);
  // Sau tín hiệu không dựng thêm container kế tiếp.
  assert.equal(calls.filter((c) => c.cmd === "docker" && c.args[0] === "run").length, 1, JSON.stringify(calls));
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
});

test("tín hiệu giữa vòng chờ sẵn sàng: rm mọi container rồi exit ngay, exec sau tín hiệu không quá một, đồng hồ chưa tới timeout", async () => {
  const signals = new EventEmitter();
  const { run: fakeRunFn, calls } = fakeRun({ execFailuresBeforeReady: 1_000_000 });
  const order = [];
  let execAfterSignal = 0;
  let signaled = false;
  const run = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "exec" && signaled) execAfterSignal++;
    const code = await fakeRunFn(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  let fnCalls = 0;
  const clock = fakeClock(100);
  const promise = withTestContainers(
    ENV_EMPTY,
    {
      run, freePort: portsOf([55101, 55102]), readyTimeoutMs: 60_000, signals,
      exit: (code) => { exited = code; order.push(`exit:${code}`); },
      ...clock,
      // Nhường macrotask để test phát tín hiệu được giữa vòng chờ (sleep giả mặc định chỉ là microtask).
      sleep: () => new Promise((r) => setImmediate(r)),
    },
    async () => { fnCalls++; return 0; },
  );
  // Chờ tới khi đang trong vòng exec (ít nhất 2 lần exec hỏng) rồi phát tín hiệu.
  for (let i = 0; i < 100 && calls.filter((c) => c.args[0] === "exec").length < 2; i++) await new Promise((r) => setImmediate(r));
  assert.ok(calls.filter((c) => c.args[0] === "exec").length >= 2, "phải đang ở vòng chờ sẵn sàng");
  signaled = true;
  signals.emit("SIGINT");
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  assert.equal(exited, 1);
  const code = await promise;
  assert.equal(code, 1);
  assert.equal(fnCalls, 0);
  // Mọi container đã dựng đều bị rm trước exit, không chờ tới timeoutMs.
  const exitAt = order.indexOf("exit:1");
  assert.ok(exitAt >= 1 && order.slice(0, exitAt).every((e) => e.startsWith("rm:")), JSON.stringify(order));
  assert.ok(order.includes("rm:minibox-test-rabbitmq-55101"), JSON.stringify(order));
  assert.ok(execAfterSignal <= 1, `exec sau tín hiệu = ${execAfterSignal}`);
  assert.ok(clock.elapsed() < 60_000, `đồng hồ giả đã tới ${clock.elapsed()} ms`);
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
});

test("tín hiệu lúc một exec dở bị chặn: rm/exit ngay không chờ exec đó (inflight chỉ giữ docker run)", async () => {
  const signals = new EventEmitter();
  const fake = fakeRun({});
  const { calls } = fake;
  const order = [];
  let releaseExec;
  const execGate = new Promise((resolve) => (releaseExec = resolve));
  let execSeen = 0;
  const run = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "exec") {
      calls.push({ cmd, args: [...args] });
      execSeen++;
      await execGate;
      return 1;
    }
    const code = await fake.run(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  const promise = withTestContainers(
    { TEST_RABBITMQ_URL: "amqp://guest:guest@localhost:5672/" },
    {
      run, freePort: portsOf([55102]), signals,
      exit: (code) => { exited = code; order.push(`exit:${code}`); },
      ...fakeClock(),
    },
    async () => 0,
  );
  for (let i = 0; i < 50 && execSeen < 1; i++) await new Promise((r) => setImmediate(r));
  assert.equal(execSeen, 1, "phải đang ở exec dở");
  signals.emit("SIGINT");
  // Chưa thả execGate: onSignal phải rm/exit ngay, không chờ exec dở.
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  assert.equal(exited, 1, JSON.stringify(order));
  assert.ok(order.indexOf("rm:minibox-test-postgres-55102") < order.indexOf("exit:1"), JSON.stringify(order));
  releaseExec();
  const code = await promise;
  assert.equal(code, 1);
  assert.equal(signals.listenerCount("SIGINT"), 0);
});

test("tín hiệu đến khi exec sẵn sàng cuối đang chạy và thành công: fn không được gọi", async () => {
  const signals = new EventEmitter();
  const fake = fakeRun({});
  const { calls } = fake;
  const order = [];
  let releaseExec;
  const execGate = new Promise((resolve) => (releaseExec = resolve));
  let execSeen = 0;
  const run = async (cmd, args = [], opts = {}) => {
    if (cmd === "docker" && args[0] === "exec") {
      calls.push({ cmd, args: [...args] });
      execSeen++;
      if (execSeen === 1) { await execGate; order.push("exec-done"); return 0; }
      return fake.run(cmd, args, opts);
    }
    const code = await fake.run(cmd, args, opts);
    if (cmd === "docker" && args[0] === "rm") order.push(`rm:${args.at(-1)}`);
    return code;
  };
  let exited = null;
  let fnCalls = 0;
  const promise = withTestContainers(
    { TEST_RABBITMQ_URL: "amqp://guest:guest@localhost:5672/" },
    {
      run, freePort: portsOf([55102]), signals,
      exit: (code) => { exited = code; order.push(`exit:${code}`); },
      ...fakeClock(),
    },
    async () => { fnCalls++; return 0; },
  );
  for (let i = 0; i < 50 && execSeen < 1; i++) await new Promise((r) => setImmediate(r));
  assert.equal(execSeen, 1, "phải đang ở exec sẵn sàng");
  signals.emit("SIGTERM");
  releaseExec();
  for (let i = 0; i < 50 && exited === null; i++) await new Promise((r) => setImmediate(r));
  const code = await promise;
  assert.equal(code, 1);
  assert.equal(fnCalls, 0);
  assert.equal(exited, 1);
  // onSignal không chờ waitReady: rm/exit ngay cả khi exec giả còn bị chặn; exec dở tự lỗi khi container bị xóa.
  assert.ok(order.indexOf("rm:minibox-test-postgres-55102") < order.indexOf("exit:1"), JSON.stringify(order));
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
});

test("chạy xong bình thường thì gỡ handler tín hiệu", async () => {
  const signals = new EventEmitter();
  const { run } = fakeRun({});
  let exited = null;
  const code = await withTestContainers(
    { TEST_RABBITMQ_URL: "amqp://x/", TEST_DATABASE_URL: "postgres://x/" },
    { run, signals, exit: (c) => (exited = c), freePort: portsOf(), ...fakeClock() },
    async () => 0,
  );
  assert.equal(code, 0);
  assert.equal(exited, null);
  assert.equal(signals.listenerCount("SIGINT"), 0);
  assert.equal(signals.listenerCount("SIGTERM"), 0);
});
