import { createServer, connect } from "node:net";
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { createGoTestReader } from "./goTestOutput.mjs";
import { run, assertRan } from "./run.mjs";

/** READY_TIMEOUT_MS là thời gian tối đa chờ container tạm sẵn sàng (60 giây). */
const READY_TIMEOUT_MS = 60_000;

/** RABBITMQ_IMAGE là image RabbitMQ 4 dùng cho container test tạm. */
const RABBITMQ_IMAGE = "rabbitmq:4-alpine@sha256:7238c0fb55d0f18f338b675113e8d09222a2bf9749cd3bccc74e88a8fae99151";

/** POSTGRES_IMAGE là image PostgreSQL 18 dùng cho container test tạm. */
const POSTGRES_IMAGE = "postgres:18.4-alpine@sha256:9a8afca54e7861fd90fab5fdf4c42477a6b1cb7d293595148e674e0a3181de15";

/**
 * freePort chọn một cổng còn trống trên 127.0.0.1 (cổng 0: hệ điều hành cấp).
 * @returns {Promise<number>}
 */
async function freePort() {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      server.close((err) => (err ? reject(err) : resolve(port)));
    });
  });
}

/**
 * sleep chờ `ms` mili giây (để test bơm thời gian có thể rút ngắn khi chờ sẵn sàng).
 * @param {number} ms
 * @returns {Promise<void>}
 */
function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * rabbitmqPackages quét backend tại cwd tìm gói có file mang build tag rabbitmq.
 * Chỉ dòng `//go:build rabbitmq` đứng độc lập mới tính; tag tổ hợp ở file khác bị bỏ qua.
 * @param {string} cwd
 * @returns {string[]}
 */
function rabbitmqPackages(cwd) {
  const packages = new Set();
  const walk = (dir, rel) => {
    let entries;
    try {
      entries = readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (entry.name.startsWith(".") || entry.name === "node_modules") continue;
      const full = path.join(dir, entry.name);
      const childRel = rel ? `${rel}/${entry.name}` : entry.name;
      if (entry.isDirectory()) {
        walk(full, childRel);
      } else if (entry.isFile() && entry.name.endsWith(".go")) {
        let text;
        try {
          text = readFileSync(full, "utf8");
        } catch {
          continue;
        }
        if (/^\/\/go:build\s+rabbitmq\s*$/m.test(text)) packages.add(`./${path.posix.dirname(childRel)}`);
      }
    }
  };
  walk(cwd, "");
  return [...packages].sort();
}

/**
 * waitForPort chờ cổng TCP trên host nhận kết nối, tối đa timeoutMs.
 * @param {number} port
 * @param {number} timeoutMs
 * @returns {Promise<boolean>}
 */
async function waitForPort(port, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() <= deadline) {
    const ok = await tcpReady(port);
    if (ok) return true;
    await sleep(Math.min(250, Math.max(0, deadline - Date.now())));
  }
  return Date.now() <= deadline && (await tcpReady(port));
}

function tcpReady(port) {
  return new Promise((resolve) => {
    const socket = connect(port, "127.0.0.1");
    socket.setTimeout(500);
    socket.once("connect", () => { socket.destroy(); resolve(true); });
    socket.once("error", () => { socket.destroy(); resolve(false); });
    socket.once("timeout", () => { socket.destroy(); resolve(false); });
  });
}

/**
 * rabbitmqTests chạy các test Go mang build tag rabbitmq trong cwd.
 * Thiếu TEST_RABBITMQ_URL hoặc TEST_DATABASE_URL thì dựng container tạm tương ứng
 * (cổng ngẫu nhiên trên 127.0.0.1, tên minibox-test-*), luôn xóa đúng container đã
 * dựng kể cả khi test hỏng. Docker không chạy, container quá 60 giây không sẵn sàng,
 * hoặc không có test nào cũng đều trả mã khác 0 kèm câu nêu lý do.
 * @param {string} cwd thư mục backend (src/backend)
 * @param {{run?: typeof run, env?: NodeJS.ProcessEnv, freePort?: () => Promise<number>, readyTimeoutMs?: number, waitReady?: (port: number, timeoutMs: number) => Promise<boolean>}} [deps]
 * @returns {Promise<number>}
 */
export async function rabbitmqTests(cwd, deps = {}) {
  const runner = deps.run ?? run;
  const env = deps.env ?? process.env;
  const portOf = deps.freePort ?? freePort;
  const timeoutMs = deps.readyTimeoutMs ?? READY_TIMEOUT_MS;
  const waitReady = deps.waitReady ?? waitForPort;

  const packages = rabbitmqPackages(cwd);
  if (packages.length === 0) {
    console.error("nhóm rabbitmq không có test nào (không có file mang tag rabbitmq)");
    return 1;
  }

  const containers = [];
  const testEnv = { ...env };
  try {
    const needDocker = !env.TEST_RABBITMQ_URL || !env.TEST_DATABASE_URL;
    if (needDocker) {
      if ((await runner("docker", ["info"], {})) !== 0) {
        console.error("Docker không chạy nên không dựng được container tạm cho nhóm rabbitmq");
        return 1;
      }
    }

    if (!env.TEST_RABBITMQ_URL) {
      const port = await portOf();
      const name = `minibox-test-rabbitmq-${port}`;
      containers.push(name);
      const password = "guest";
      testEnv.TEST_RABBITMQ_URL = `amqp://guest:${password}@127.0.0.1:${port}/`;
      const code = await runner("docker", [
        "run", "-d", "--rm",
        "--name", name,
        "-p", `127.0.0.1:${port}:5672`,
        "-e", `RABBITMQ_DEFAULT_USER=guest`,
        "-e", `RABBITMQ_DEFAULT_PASS=${password}`,
        RABBITMQ_IMAGE,
      ], {});
      if (code !== 0) {
        console.error(`không dựng được container RabbitMQ tạm ${name} (mã ${code})`);
        return 1;
      }
    }
    if (!env.TEST_DATABASE_URL) {
      const port = await portOf();
      const name = `minibox-test-postgres-${port}`;
      containers.push(name);
      const password = "postgres";
      testEnv.TEST_DATABASE_URL = `postgres://postgres:${password}@127.0.0.1:${port}/postgres?sslmode=disable`;
      const code = await runner("docker", [
        "run", "-d", "--rm",
        "--name", name,
        "-p", `127.0.0.1:${port}:5432`,
        "-e", `POSTGRES_PASSWORD=${password}`,
        "-e", `POSTGRES_DB=postgres`,
        POSTGRES_IMAGE,
      ], {});
      if (code !== 0) {
        console.error(`không dựng được container PostgreSQL tạm ${name} (mã ${code})`);
        return 1;
      }
    }

    // Chờ sẵn sàng đối với các container vừa dựng.
    for (const name of containers) {
      const port = Number(new URL(testEnv[name.includes("rabbitmq") ? "TEST_RABBITMQ_URL" : "TEST_DATABASE_URL"]).port);
      const ok = await waitReady(port, timeoutMs);
      if (!ok) {
        console.error(`container ${name} không sẵn sàng sau 60 giây`);
        return 1;
      }
    }

    const reader = createGoTestReader((s) => process.stdout.write(s));
    const code = await runner("go", ["test", "-json", "-tags", "rabbitmq", ...packages], {
      cwd,
      env: testEnv,
      onStdout: (s) => reader.push(s),
    });
    reader.end();
    if (code !== 0) {
      return code;
    }
    try {
      assertRan("rabbitmq", reader.count);
    } catch {
      console.error("nhóm rabbitmq không có test nào");
      return 1;
    }
    return 0;
  } catch (e) {
    console.error(e.message);
    return 1;
  } finally {
    for (const name of containers) {
      await runner("docker", ["rm", "-f", name], {});
    }
  }
}

