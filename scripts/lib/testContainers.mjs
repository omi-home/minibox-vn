import { createServer } from "node:net";
import { run } from "./run.mjs";

/** READY_TIMEOUT_MS là thời gian tối đa chờ một container tạm sẵn sàng (60 giây). */
export const READY_TIMEOUT_MS = 60_000;

/** RABBITMQ_IMAGE là image RabbitMQ 4 dùng cho container test tạm (ghim digest). */
const RABBITMQ_IMAGE = "rabbitmq:4-alpine@sha256:7238c0fb55d0f18f338b675113e8d09222a2bf9749cd3bccc74e88a8fae99151";

/** POSTGRES_IMAGE là image PostgreSQL 18 dùng cho container test tạm (ghim digest). */
const POSTGRES_IMAGE = "postgres:18.4-alpine@sha256:9a8afca54e7861fd90fab5fdf4c42477a6b1cb7d293595148e674e0a3181de15";

/** POLL_MS là khoảng chờ giữa hai lần hỏi dịch vụ sẵn sàng. */
const POLL_MS = 250;

/**
 * SERVICE_SPECS mô tả hai container test tạm cần dựng khi thiếu URL tương ứng.
 * RabbitMQ chạy với `--user rabbitmq`: nếu không, `rabbitmq-diagnostics` chạy
 * bằng root lúc container mới khởi động sẽ tạo `.erlang.cookie` sai chủ sở hữu
 * và RabbitMQ thoát với lỗi `eacces` (đã tái hiện thật trên máy host).
 */
const SERVICE_SPECS = [
  {
    envKey: "TEST_RABBITMQ_URL",
    label: "RabbitMQ",
    namePrefix: "minibox-test-rabbitmq-",
    containerPort: 5672,
    image: RABBITMQ_IMAGE,
    // `--user rabbitmq` bắt buộc: xem chú thích SERVICE_SPECS ở đầu file.
    runArgs: ["--user", "rabbitmq", "-e", "RABBITMQ_DEFAULT_USER=guest", "-e", "RABBITMQ_DEFAULT_PASS=guest"],
    url: (port) => `amqp://guest:guest@127.0.0.1:${port}/`,
    readyArgs: ["rabbitmq-diagnostics", "-q", "check_port_connectivity"],
  },
  {
    envKey: "TEST_DATABASE_URL",
    label: "PostgreSQL",
    namePrefix: "minibox-test-postgres-",
    containerPort: 5432,
    image: POSTGRES_IMAGE,
    runArgs: ["-e", "POSTGRES_PASSWORD=postgres", "-e", "POSTGRES_DB=postgres"],
    url: (port) => `postgres://postgres:postgres@127.0.0.1:${port}/postgres?sslmode=disable`,
    // Cần `-h 127.0.0.1`: server tạm lúc khởi tạo chỉ nghe Unix socket, `pg_isready`
    // không có `-h` sẽ báo sẵn sàng quá sớm.
    readyArgs: ["pg_isready", "-h", "127.0.0.1", "-U", "postgres"],
  },
];

/**
 * freePort chọn một cổng còn trống trên 127.0.0.1 (cổng 0: hệ điều hành cấp ngẫu nhiên).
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
 * defaultSleep chờ `ms` mili giây thật (test tiêm sleep giả để không chờ thật).
 * @param {number} ms
 * @returns {Promise<void>}
 */
function defaultSleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * waitReady hỏi chính dịch vụ bằng `docker exec` tới khi đạt hoặc quá hạn.
 * @param {{run: typeof run, sleep: (ms: number) => Promise<void>, now: () => number}} deps
 * @param {string} name tên container
 * @param {string[]} readyArgs lệnh hỏi sẵn sàng chạy trong container
 * @param {number} timeoutMs hạn chờ tối đa
 * @returns {Promise<boolean>}
 */
async function waitReady(deps, name, readyArgs, timeoutMs) {
  const deadline = deps.now() + timeoutMs;
  for (;;) {
    if ((await deps.run("docker", ["exec", name, ...readyArgs], {})) === 0) return true;
    if (deps.now() >= deadline) return false;
    await deps.sleep(POLL_MS);
  }
}

/**
 * removeContainers xóa các container trong danh sách dùng chung.
 * @param {typeof run} runner
 * @param {string[]} names danh sách tên dùng chung, bị rỗng hóa sau khi xóa
 * @returns {Promise<void>}
 */
async function removeContainers(runner, names) {
  const todo = names.splice(0, names.length);
  for (const name of todo) await runner("docker", ["rm", "-f", name], {});
}

/**
 * ensureTestContainers dựng container tạm cho từng URL còn thiếu trong env,
 * chờ chính dịch vụ sẵn sàng qua `docker exec`. Tên container được ghi vào
 * `deps.containers` (danh sách dùng chung) TRƯỚC khi gọi `docker run` để
 * handler tín hiệu xóa đúng kể cả khi tiến trình sắp thoát.
 * Docker không chạy, `docker run` hỏng, hoặc container quá hạn không sẵn sàng
 * đều ném lỗi nêu rõ container/bước.
 * @param {NodeJS.ProcessEnv} env biến môi trường hiện tại (không bị sửa)
 * @param {{run?: typeof run, freePort?: () => Promise<number>, readyTimeoutMs?: number, sleep?: (ms: number) => Promise<void>, now?: () => number, containers?: string[], inflight?: {promise: Promise<unknown> | null}, isStopped?: () => boolean}} [deps]
 * @returns {Promise<{env: NodeJS.ProcessEnv, containers: string[], cleanup: () => Promise<void>}>}
 */
export async function ensureTestContainers(env, deps = {}) {
  const runner = deps.run ?? run;
  const portOf = deps.freePort ?? freePort;
  const timeoutMs = deps.readyTimeoutMs ?? READY_TIMEOUT_MS;
  const sleep = deps.sleep ?? defaultSleep;
  const now = deps.now ?? Date.now;
  const containers = deps.containers ?? [];
  const cleanup = () => removeContainers(runner, containers);
  const needed = SERVICE_SPECS.filter((s) => !env[s.envKey]);
  const outEnv = { ...env };
  if (needed.length === 0) return { env: outEnv, containers, cleanup };
  if ((await runner("docker", ["info"], {})) !== 0) {
    throw new Error("Docker không chạy nên không dựng được container tạm");
  }
  for (const spec of needed) {
    if (deps.isStopped?.()) throw new Error("đã dừng theo tín hiệu");
    const port = await portOf();
    const name = `${spec.namePrefix}${port}`;
    containers.push(name);
    outEnv[spec.envKey] = spec.url(port);
    const runPromise = runner("docker", ["run", "-d", "--rm", "--name", name, "-p", `127.0.0.1:${port}:${spec.containerPort}`, ...spec.runArgs, spec.image], {});
    if (deps.inflight) deps.inflight.promise = runPromise;
    let runCode;
    try {
      runCode = await runPromise;
    } finally {
      if (deps.inflight) deps.inflight.promise = null;
    }
    if (runCode !== 0) throw new Error(`không dựng được container ${spec.label} tạm ${name} (mã ${runCode})`);
    if (deps.isStopped?.()) throw new Error("đã dừng theo tín hiệu");
    // Tín hiệu tới trong lúc chờ sẵn sàng: onSignal cũng chờ exec đang chạy qua inflight.
    const readyPromise = waitReady({ run: runner, sleep, now }, name, spec.readyArgs, timeoutMs);
    if (deps.inflight) deps.inflight.promise = readyPromise;
    let ready;
    try {
      ready = await readyPromise;
    } finally {
      if (deps.inflight) deps.inflight.promise = null;
    }
    if (!ready) throw new Error(`container ${spec.label} tạm ${name} không sẵn sàng sau ${timeoutMs} ms`);
  }
  return { env: outEnv, containers, cleanup };
}

/**
 * withTestContainers chạy `fn(env)` với các container tạm đã sẵn sàng, luôn xóa
 * container khi xong kể cả khi dựng/chạy hỏng. Danh sách tên dùng chung được
 * ghi TRƯỚC mỗi lần `docker run`; SIGINT/SIGTERM tự xóa mọi tên trong danh sách
 * rồi mới gọi `exit(1)` — không dựa vào `catch`, vì `process.exit` thật kết thúc
 * ngay. Tín hiệu thứ hai khi đang dọn không dọn lại lần nữa (danh sách đã rỗng).
 * Handler được gỡ khi hàm trả về trong mọi trường hợp.
 * @template T
 * @param {NodeJS.ProcessEnv} env
 * @param {{run?: typeof run, freePort?: () => Promise<number>, readyTimeoutMs?: number, sleep?: (ms: number) => Promise<void>, now?: () => number, signals?: import("node:events").EventEmitter, exit?: (code: number) => void}} [deps]
 * @param {(env: NodeJS.ProcessEnv) => Promise<T>} fn
 * @returns {Promise<number>} mã của fn, hoặc 1 khi dựng container hỏng / fn ném lỗi
 */
export async function withTestContainers(env, deps = {}, fn) {
  const runner = deps.run ?? run;
  const signals = deps.signals ?? process;
  const exit = deps.exit ?? ((code) => process.exit(code));
  const containers = [];
  const inflight = { promise: null };
  let stopping = false;
  const onSignal = async () => {
    if (stopping) return;
    stopping = true;
    if (inflight.promise) {
      try {
        await inflight.promise;
      } catch {
        // docker run/exec lỗi vẫn phải rm đúng tên đã ghi trước khi gọi run.
      }
    }
    await removeContainers(runner, containers);
    exit(1);
  };
  signals.on("SIGINT", onSignal);
  signals.on("SIGTERM", onSignal);
  try {
    let handle;
    try {
      handle = await ensureTestContainers(env, { ...deps, containers, inflight, isStopped: () => stopping });
    } catch (e) {
      console.error(e.message);
      await removeContainers(runner, containers);
      return 1;
    }
    if (stopping) return 1;
    try {
      return await fn(handle.env);
    } catch (e) {
      console.error(e.message);
      return 1;
    } finally {
      await removeContainers(runner, containers);
    }
  } finally {
    signals.off("SIGINT", onSignal);
    signals.off("SIGTERM", onSignal);
  }
}
