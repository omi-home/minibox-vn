import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { provisionRabbitmq, rabbitmqPermissions } from "../lib/rabbitmq.mjs";

const ADMIN_PASSWORD = "mat-khau-admin-A123";
const IDENTITY_PASSWORD = "mat-khau-identity-B456";
const CONTAINER = "minibox-vn-dev-infra-rabbitmq";

async function makeSecrets() {
  const dir = await mkdtemp(path.join(os.tmpdir(), "rabbitmq-test-"));
  await writeFile(path.join(dir, "rabbitmq.admin.password"), `${ADMIN_PASSWORD}\n`);
  await writeFile(path.join(dir, "rabbitmq.identity.password"), `${IDENTITY_PASSWORD}\n`);
  return dir;
}

function commandOf(args) {
  const i = args.indexOf("rabbitmqctl");
  return i < 0 ? "" : (args[i + 1] ?? "");
}

/**
 * Bộ exec giả mô phỏng RabbitMQ 4.4.1 thật: user trong `existing` thì
 * `change_password` trả 0 và `add_user` trả 70; user chưa có thì
 * `change_password` trả 67 và `add_user` trả 0. `failAt` là chỉ số cuộc gọi
 * trả 1. Mọi cuộc gọi đều được ghi lại.
 */
function fakeExec({ failAt = -1, existing = new Set(["minibox-admin", "identity", "guest"]) } = {}) {
  const calls = [];
  const exec = async (args, input) => {
    const index = calls.length;
    calls.push({ args: [...args], input: input ?? "" });
    const cmd = commandOf(args);
    const after = args.slice(args.indexOf(cmd) + 1);
    const userArg = cmd === "set_permissions" ? after[2] : after[0];
    if (index === failAt) return 1;
    if (cmd === "change_password") return existing.has(userArg) ? 0 : 67;
    if (cmd === "add_user") {
      if (existing.has(userArg)) return 70;
      existing.add(userArg);
      return 0;
    }
    if (cmd === "set_permissions" && !existing.has(userArg)) return 67;
    if (cmd === "delete_user") {
      existing.delete(userArg);
      return 0;
    }
    return 0;
  };
  return { calls, exec };
}

test("quyền của identity: configure và write đều là ^identity\\.", () => {
  const p = rabbitmqPermissions("identity");
  assert.equal(p.configure, "^identity\\.");
  assert.equal(p.write, "^identity\\.");
  assert.equal(p.read, "^(identity\\..*|[a-z0-9_]+\\.[A-Z][A-Za-z0-9]*\\.v[0-9]+)$");
});

test("identity.AccountRegistered.v1 tạo và ghi được", () => {
  const p = rabbitmqPermissions("identity");
  assert.match("identity.AccountRegistered.v1", new RegExp(p.configure));
  assert.match("identity.AccountRegistered.v1", new RegExp(p.write));
});

test("localization.locale-changed không đọc, không ghi được", () => {
  const p = rabbitmqPermissions("identity");
  assert.doesNotMatch("localization.locale-changed", new RegExp(p.read));
  assert.doesNotMatch("localization.locale-changed", new RegExp(p.write));
});

test("localization.LocaleChanged.v1 chỉ đọc được", () => {
  const p = rabbitmqPermissions("identity");
  assert.match("localization.LocaleChanged.v1", new RegExp(p.read));
  assert.doesNotMatch("localization.LocaleChanged.v1", new RegExp(p.write));
  assert.doesNotMatch("localization.LocaleChanged.v1", new RegExp(p.configure));
});

test("identityx.a không ghi được", () => {
  const p = rabbitmqPermissions("identity");
  assert.doesNotMatch("identityx.a", new RegExp(p.write));
  assert.doesNotMatch("identityx.a", new RegExp(p.configure));
});

test("mật khẩu chỉ đi qua stdin, không nằm trong tham số", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec();
  await provisionRabbitmq(CONTAINER, dir, exec);

  const everything = JSON.stringify(calls.map((c) => c.args));
  assert.ok(!everything.includes(ADMIN_PASSWORD), "mật khẩu admin xuất hiện trong args");
  assert.ok(!everything.includes(IDENTITY_PASSWORD), "mật khẩu identity xuất hiện trong args");

  const inputs = calls.map((c) => c.input ?? "").join("\n");
  assert.ok(inputs.includes(ADMIN_PASSWORD), "mật khẩu admin không nằm trong stdin");
  assert.ok(inputs.includes(IDENTITY_PASSWORD), "mật khẩu identity không nằm trong stdin");

  for (const c of calls) {
    assert.equal(c.args[0], "exec");
    assert.equal(c.args[1], "-i");
    assert.equal(c.args[2], CONTAINER);
    assert.equal(c.args[3], "rabbitmqctl");
  }
});

test("user đã có: change_password trước, thứ tự lệnh và tham số đúng đặc tả", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec();
  await provisionRabbitmq(CONTAINER, dir, exec);

  const commands = calls.map((c) => commandOf(c.args));
  assert.deepEqual(commands, [
    "change_password",
    "set_user_tags",
    "set_permissions",
    "change_password",
    "set_user_tags",
    "set_permissions",
    "delete_user",
  ]);

  // admin: change_password minibox-admin, tag administrator, toàn quyền trên vhost /.
  assert.deepEqual(calls[0].args.slice(4), ["change_password", "minibox-admin"]);
  assert.deepEqual(calls[1].args.slice(4), ["set_user_tags", "minibox-admin", "administrator"]);
  assert.deepEqual(calls[2].args.slice(4), ["set_permissions", "--vhost", "/", "minibox-admin", ".*", ".*", ".*"]);

  // service: change_password identity, không thẻ, quyền đúng chuỗi đặc tả.
  assert.deepEqual(calls[3].args.slice(4), ["change_password", "identity"]);
  assert.deepEqual(calls[4].args.slice(4), ["set_user_tags", "identity"]);
  assert.deepEqual(calls[5].args.slice(4), [
    "set_permissions",
    "--vhost",
    "/",
    "identity",
    "^identity\\.",
    "^identity\\.",
    "^(identity\\..*|[a-z0-9_]+\\.[A-Z][A-Za-z0-9]*\\.v[0-9]+)$",
  ]);

  assert.deepEqual(calls[6].args.slice(4), ["delete_user", "guest"]);
});

test("user chưa có: change_password trả 67 rồi add_user với cùng stdin", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec({ existing: new Set(["guest"]) });
  await provisionRabbitmq(CONTAINER, dir, exec);

  const commands = calls.map((c) => commandOf(c.args));
  assert.deepEqual(commands, [
    "change_password",
    "add_user",
    "set_user_tags",
    "set_permissions",
    "change_password",
    "add_user",
    "set_user_tags",
    "set_permissions",
    "delete_user",
  ]);

  assert.deepEqual(calls[0].args.slice(4), ["change_password", "minibox-admin"]);
  assert.deepEqual(calls[1].args.slice(4), ["add_user", "minibox-admin"]);
  assert.equal(calls[0].input, `${ADMIN_PASSWORD}\n`);
  assert.equal(calls[1].input, calls[0].input);
  assert.deepEqual(calls[4].args.slice(4), ["change_password", "identity"]);
  assert.deepEqual(calls[5].args.slice(4), ["add_user", "identity"]);
  assert.equal(calls[4].input, `${IDENTITY_PASSWORD}\n`);
  assert.equal(calls[5].input, calls[4].input);
});

test("chạy lại không đổi kết quả: user đã có thì không gọi add_user", async () => {
  const dir = await makeSecrets();
  const existing = new Set(["guest"]);
  const { calls, exec } = fakeExec({ existing });
  await provisionRabbitmq(CONTAINER, dir, exec);
  assert.equal(calls.filter((c) => commandOf(c.args) === "add_user").length, 2);

  // Ở lần chạy này guest đã bị xóa, nên set_permissions chỉ chạy khi user tồn tại.
  existing.add("guest");
  calls.length = 0;
  await provisionRabbitmq(CONTAINER, dir, exec);
  const commands = calls.map((c) => commandOf(c.args));
  assert.deepEqual(commands, [
    "change_password",
    "set_user_tags",
    "set_permissions",
    "change_password",
    "set_user_tags",
    "set_permissions",
    "delete_user",
  ]);
});

test("lệnh lỗi thì ném lỗi nêu tên bước, không lộ mật khẩu và không chạy lệnh sau", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec({ failAt: 0 });
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    assert.ok(e.message.includes("minibox-admin"), e.message);
    assert.ok(e.message.includes("change_password"), e.message);
    return true;
  });
  assert.equal(calls.length, 1);
});

test("set_permissions lỗi nêu tên user và bước set_permissions, không lộ mật khẩu, không chạy lệnh sau", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec({ failAt: 5 });
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(e.message.includes("identity"), e.message);
    assert.ok(e.message.includes("set_permissions"), e.message);
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    return true;
  });
  assert.equal(calls.length, 6);
});

test("add_user lỗi thì dừng ngay, không chạy set_user_tags", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec({ existing: new Set(["identity", "guest"]), failAt: 1 });
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(e.message.includes("add_user"), e.message);
    assert.ok(e.message.includes("minibox-admin"), e.message);
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    return true;
  });
  assert.equal(calls.length, 2);
});

test("thiếu file mật khẩu thì ném lỗi nêu tên file, không gọi exec", async () => {
  const dir = await mkdtemp(path.join(os.tmpdir(), "rabbitmq-test-"));
  const { calls, exec } = fakeExec();
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), /rabbitmq\.admin\.password/);
  assert.equal(calls.length, 0);

  await writeFile(path.join(dir, "rabbitmq.admin.password"), `${ADMIN_PASSWORD}\n`);
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), /rabbitmq\.identity\.password/);
  assert.equal(calls.length, 0);
});

test("tên container không hợp lệ thì ném lỗi, không gọi exec", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec();
  await assert.rejects(provisionRabbitmq("../../etc/passwd", dir, exec), /tên container không hợp lệ/);
  await assert.rejects(provisionRabbitmq("", dir, exec), /tên container không hợp lệ/);
  assert.equal(calls.length, 0);
});

/**
 * fakeDockerViaPath tạo một lệnh `docker` giả trên thư mục tạm: chạy
 * `process.execPath` với một script Node ghi argv và stdin xuống `logFile`.
 * Script đóng vai docker được chạy qua cả Windows lẫn Linux.
 */
async function fakeDockerViaPath() {
  const dir = await mkdtemp(path.join(os.tmpdir(), "fake-docker-"));
  const logFile = path.join(dir, "log.json");
  const runner = path.join(dir, "docker-runner.cjs");
  const runnerBody = [
    "const fs = require('node:fs');",
    "let data = '';",
    "process.stdin.setEncoding('utf8');",
    "process.stdin.on('data', (c) => { data += c; });",
    "process.stdin.on('end', () => {",
    "  fs.appendFileSync(process.argv[2], JSON.stringify({ argv: process.argv.slice(3), stdin: data }) + '\\n');",
    "});",
    "",
  ].join("\n");
  await writeFile(runner, runnerBody);
  const scriptName = process.platform === "win32" ? "docker.cmd" : "docker";
  const script = path.join(dir, scriptName);
  if (process.platform === "win32") {
    await writeFile(script, `@echo off\r\n"${process.execPath}" "${runner}" "${logFile}" %*\r\n`);
  } else {
    await writeFile(script, `#!/bin/sh\nexec "${process.execPath}" "${runner}" "${logFile}" "$@"\n`);
    const { chmod } = await import("node:fs/promises");
    await chmod(script, 0o755);
  }
  return { dir, logFile };
}

test("rabbitmqExec mặc định: docker giả trên PATH ghi argv không chứa mật khẩu, stdin chứa mật khẩu", async () => {
  const { dir, logFile } = await fakeDockerViaPath();
  const secrets = await makeSecrets();
  const prevPath = process.env.PATH;
  process.env.PATH = `${dir}${path.delimiter}${prevPath ?? ""}`;
  try {
    await provisionRabbitmq(CONTAINER, secrets);
  } finally {
    if (prevPath === undefined) delete process.env.PATH;
    else process.env.PATH = prevPath;
  }
  const raw = await readFile(logFile, "utf8");
  const records = raw.trim().split("\n").map((l) => JSON.parse(l));
  const allArgv = JSON.stringify(records.map((r) => r.argv));
  const allStdin = records.map((r) => r.stdin).join("\n");
  assert.ok(records.length >= 7, `docker giả phải nhận mọi lệnh, nhận ${records.length}`);
  assert.ok(!allArgv.includes(ADMIN_PASSWORD), "mật khẩu admin xuất hiện trong argv");
  assert.ok(!allArgv.includes(IDENTITY_PASSWORD), "mật khẩu identity xuất hiện trong argv");
  assert.ok(allStdin.includes(ADMIN_PASSWORD), "mật khẩu admin không nằm trong stdin");
  assert.ok(allStdin.includes(IDENTITY_PASSWORD), "mật khẩu identity không nằm trong stdin");
});

test("rabbitmqExec mặc định: lệnh không tồn tại thì lỗi nêu bước, không chạy tiếp", async () => {
  const emptyDir = await mkdtemp(path.join(os.tmpdir(), "empty-path-"));
  const secrets = await makeSecrets();
  const prevPath = process.env.PATH;
  process.env.PATH = emptyDir;
  try {
    await assert.rejects(provisionRabbitmq(CONTAINER, secrets), (e) => {
      assert.ok(e.message.includes("change_password"), e.message);
      assert.ok(e.message.includes("minibox-admin"), e.message);
      assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
      assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
      return true;
    });
  } finally {
    if (prevPath === undefined) delete process.env.PATH;
    else process.env.PATH = prevPath;
  }
});

test("exec ném lỗi thì bọc thành lỗi nêu bước, không lộ mật khẩu, không chạy tiếp", async () => {
  const dir = await makeSecrets();
  let called = 0;
  const exec = async () => {
    called += 1;
    throw new Error(`bơm ${ADMIN_PASSWORD} ${IDENTITY_PASSWORD}`);
  };
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    assert.ok(e.message.includes("change_password"), e.message);
    assert.ok(e.message.includes("minibox-admin"), e.message);
    return true;
  });
  assert.equal(called, 1);
});
