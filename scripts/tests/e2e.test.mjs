import test from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { mkdtemp } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { E2E, E2E_PROJECT, runE2e } from "../e2e.mjs";
import { DEV } from "../dev.mjs";

/** deps giả ghi mọi lần gọi; `playwrightCode` là mã trả của Playwright. */
function fakeDeps(playwrightCode = 0, { upFails = false, downFails = false } = {}) {
  const calls = { up: [], down: [], playwright: [], build: [], createOwner: [], removed: [] };
  const deps = {
    stackUp: async (opts) => {
      calls.up.push(opts);
      if (upFails) throw new Error("stackUp hỏng");
    },
    stackDown: async (opts) => {
      calls.down.push(opts);
      if (downFails) throw new Error("stackDown hỏng");
    },
    playwright: async (args, opts) => {
      calls.playwright.push({ args, opts });
      return playwrightCode;
    },
    buildImages: async (tag) => {
      calls.build.push(tag);
      return 0;
    },
    activationLink: (project, secretsDir) => {
      calls.createOwner.push({ project, secretsDir });
      return `http://localhost:${3111}/activate#token=test-token`;
    },
    // Chuỗi cố định, không chạm đĩa: thư mục giả không tồn tại để test ghi nhận việc gọi removeDir.
    tmpdir: async () => "/tmp/e2e-fake",
    removeDir: async (dir) => {
      calls.removed.push(dir);
    },
    log: () => {},
  };
  return { calls, deps };
}

test("E2E dùng project minibox-e2e với cổng riêng (không phải cổng dev 3101/5433)", async () => {
  assert.equal(E2E_PROJECT, "minibox-e2e");
  assert.equal(E2E.project, "minibox-e2e");
  assert.notEqual(E2E.ports.admin, 3101);
  assert.notEqual(E2E.ports.postgres, 5433);
  assert.ok(E2E.ports.admin > 0 && E2E.ports.postgres > 0);
});

test("E2E khai cổng RabbitMQ khác cổng dev (5683/15683)", async () => {
  assert.equal(E2E.ports.rabbitmq, 5683);
  assert.equal(E2E.ports.rabbitmqManagement, 15683);
  assert.notEqual(E2E.ports.rabbitmq, DEV.ports.rabbitmq);
  assert.notEqual(E2E.ports.rabbitmqManagement, DEV.ports.rabbitmqManagement);
});

test("runE2e dựng stack e2e, chạy Playwright rồi hạ stack", async () => {
  const { calls, deps } = fakeDeps(0);
  const code = await runE2e([], deps);
  assert.equal(code, 0);
  assert.equal(calls.build.length, 1);
  assert.equal(calls.up.length, 1);
  assert.equal(calls.up[0].project, "minibox-e2e");
  assert.deepEqual(calls.up[0].ports, E2E.ports);
  assert.equal(calls.playwright.length, 1);
  assert.equal(calls.down.length, 1);
  assert.equal(calls.down[0].project, "minibox-e2e");
  assert.equal(calls.down[0].volumes, true);
});

test("luôn hạ stack kể cả khi Playwright hỏng; mã thoát là của Playwright", async () => {
  const { calls, deps } = fakeDeps(7);
  const code = await runE2e([], deps);
  assert.equal(code, 7);
  assert.equal(calls.down.length, 1);
  assert.equal(calls.down[0].project, "minibox-e2e");
});

test("không bao giờ nhắm minibox-dev (của repo cũ) hay project dev", async () => {
  for (const pc of [0, 1]) {
    const { calls, deps } = fakeDeps(pc);
    await runE2e([], deps);
    const touched = JSON.stringify(calls);
    assert.ok(!touched.includes("minibox-dev"), touched);
    assert.ok(!touched.includes("minibox-vn-dev"), touched);
    for (const u of calls.up) assert.equal(u.project, "minibox-e2e");
    for (const d of calls.down) assert.equal(d.project, "minibox-e2e");
  }
});

test("stackUp hỏng thì vẫn hạ stack và trả mã khác 0", async () => {
  const { calls, deps } = fakeDeps(0, { upFails: true });
  const code = await runE2e([], deps);
  assert.notEqual(code, 0);
  assert.equal(calls.down.length, 1);
  assert.equal(calls.playwright.length, 0);
});

test("stackDown hỏng không che mã thoát của Playwright", async () => {
  const { calls, deps } = fakeDeps(3, { downFails: true });
  const code = await runE2e([], deps);
  assert.equal(code, 3);
  assert.equal(calls.down.length, 1);
});

test("Playwright nhận baseURL của cổng admin e2e và link kích hoạt", async () => {
  const { calls, deps } = fakeDeps(0);
  await runE2e([], deps);
  const { opts } = calls.playwright[0];
  assert.ok(opts.env.E2E_ACTIVATION_URL.length > 0, "link kích hoạt phải truyền cho Playwright");
  assert.equal(opts.env.E2E_BASE_URL, `http://localhost:${E2E.ports.admin}`);
});

test("xóa thư mục secret tạm sau khi hạ stack, kể cả khi Playwright hoặc stackDown hỏng", async () => {
  for (const pc of [0, 1]) {
    const { calls, deps } = fakeDeps(pc);
    const code = await runE2e([], deps);
    assert.equal(code, pc);
    assert.equal(calls.removed.length, 1);
  }
  const { calls, deps } = fakeDeps(0, { downFails: true });
  await runE2e([], deps);
  assert.equal(calls.removed.length, 1);
  assert.equal(calls.removed[0], "/tmp/e2e-fake");
});

test("removeDir thật xóa thư mục khỏi đĩa sau khi chạy", async () => {
  const { deps } = fakeDeps(0);
  // Không ghi đè removeDir: dùng bản thật của runE2e. tmpdir ghi lại đường dẫn thật để kiểm tra.
  const { removeDir: _ignored, ...realDeps } = deps;
  let captured = "";
  const code = await runE2e([], {
    ...realDeps,
    tmpdir: async () => {
      captured = await mkdtemp(path.join(os.tmpdir(), "e2e-real-"));
      return captured;
    },
  });
  assert.equal(code, 0);
  assert.ok(captured.length > 0, "tmpdir thật phải trả một đường dẫn");
  assert.equal(existsSync(captured), false, "thư mục secret tạm phải bị xóa khỏi đĩa");
});

