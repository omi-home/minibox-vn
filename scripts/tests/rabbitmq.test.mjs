import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, writeFile } from "node:fs/promises";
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

/** Bộ exec giả: trả 0 mặc định, trừ điểm lỗi do điểm kiểm chỉ định; ghi lại mọi cuộc gọi. */
function fakeExec({ failAt = -1, existingUsers = [] } = {}) {
  const calls = [];
  const exec = async (args, input) => {
    const index = calls.length;
    calls.push({ args: [...args], input });
    if (index === failAt) return 1;
    if (commandOf(args) === "list_users") return 0;
    return 0;
  };
  return { calls, exec, existingUsers };
}

// --- Quyền: chuỗi đúng như đặc tả, và kiểm regex trên các tên cụ thể. ---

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

// --- provisionRabbitmq. ---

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

test("thứ tự lệnh: admin có administrator, guest bị xóa, service có quyền trên / và tag rỗng", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec();
  await provisionRabbitmq(CONTAINER, dir, exec);

  const commands = calls.map((c) => commandOf(c.args));
  assert.deepEqual(commands, [
    "list_users",
    "add_user",
    "change_password",
    "set_user_tags",
    "set_permissions",
    "add_user",
    "change_password",
    "set_user_tags",
    "set_permissions",
    "delete_user",
  ]);

  // admin: add_user minibox-admin, change_password minibox-admin,
  // set_user_tags minibox-admin administrator, quyền đầy đủ trên vhost /.
  assert.deepEqual(calls[1].args.slice(4), ["add_user", "minibox-admin"]);
  assert.deepEqual(calls[2].args.slice(4), ["change_password", "minibox-admin"]);
  assert.deepEqual(calls[3].args.slice(4), ["set_user_tags", "minibox-admin", "administrator"]);
  assert.deepEqual(calls[4].args.slice(4), ["set_permissions", "--vhost", "/", "minibox-admin", ".*", ".*", ".*"]);

  // service: add_user identity, change_password identity, set_user_tags identity (không thẻ),
  // set_permissions --vhost / identity <configure> <write> <read> đúng chuỗi đặc tả.
  assert.deepEqual(calls[5].args.slice(4), ["add_user", "identity"]);
  assert.deepEqual(calls[6].args.slice(4), ["change_password", "identity"]);
  assert.deepEqual(calls[7].args.slice(4), ["set_user_tags", "identity"]);
  assert.deepEqual(calls[8].args.slice(4), [
    "set_permissions",
    "--vhost",
    "/",
    "identity",
    "^identity\\.",
    "^identity\\.",
    "^(identity\\..*|[a-z0-9_]+\\.[A-Z][A-Za-z0-9]*\\.v[0-9]+)$",
  ]);

  assert.deepEqual(calls[9].args.slice(4), ["delete_user", "guest"]);
});

test("user đã có thì đổi mật khẩu; user chưa có thì tạo rồi đổi (chạy lại không lỗi)", async () => {
  const dir = await makeSecrets();
  // Lần 1: user chưa tồn tại, add_user thành công, change_password cũng chạy.
  // Lần 2: user đã tồn tại, add_user bị từ chối nhưng vẫn chạy tiếp và đổi mật khẩu xong.
  let addUserFailedOnce = false;
  const commands = [];
  const exec = async (args, input) => {
    const cmd = commandOf(args);
    commands.push(cmd);
    if (cmd === "add_user" && !addUserFailedOnce) {
      addUserFailedOnce = true;
      return 65;
    }
    return 0;
  };
  await provisionRabbitmq(CONTAINER, dir, exec);
  assert.equal(commands.filter((c) => c === "add_user").length, 2, "phải thử add_user cho admin và identity");
  assert.equal(commands.filter((c) => c === "change_password").length, 2, "phải change_password cho cả hai user");
  assert.equal(commands.filter((c) => c === "set_user_tags").length, 2);
  assert.equal(commands.filter((c) => c === "set_permissions").length, 2);
});

test("guest bị xóa; guest không tồn tại vẫn xong", async () => {
  const dir = await makeSecrets();
  const { calls, exec } = fakeExec();
  await provisionRabbitmq(CONTAINER, dir, exec);
  const del = calls.filter((c) => commandOf(c.args) === "delete_user");
  assert.equal(del.length, 1);
  assert.deepEqual(del[0].args.slice(4), ["delete_user", "guest"]);

  // guest đã biến mất: delete_user trả 67, provision vẫn hoàn tất.
  const second = fakeExec();
  const exec2 = async (args, input) => {
    if (commandOf(args) === "delete_user") return 67;
    return second.exec(args, input);
  };
  await provisionRabbitmq(CONTAINER, dir, exec2);
});

test("lệnh lỗi thì ném lỗi nêu tên bước, không lộ mật khẩu", async () => {
  const dir = await makeSecrets();
  const { exec } = fakeExec({ failAt: 2 });
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    assert.ok(e.message.includes("minibox-admin"), e.message);
    assert.ok(e.message.includes("change_password"), e.message);
    return true;
  });
});

test("set_permissions lỗi nêu tên user và bước set_permissions, không lộ mật khẩu", async () => {
  const dir = await makeSecrets();
  const { exec } = fakeExec({ failAt: 8 });
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(e.message.includes("identity"), e.message);
    assert.ok(e.message.includes("set_permissions"), e.message);
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    return true;
  });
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

test("exec ném lỗi thì bọc thành lỗi nêu bước, không lộ mật khẩu", async () => {
  const dir = await makeSecrets();
  const exec = async () => {
    throw new Error(`bơm ${ADMIN_PASSWORD} ${IDENTITY_PASSWORD}`);
  };
  await assert.rejects(provisionRabbitmq(CONTAINER, dir, exec), (e) => {
    assert.ok(!e.message.includes(ADMIN_PASSWORD), e.message);
    assert.ok(!e.message.includes(IDENTITY_PASSWORD), e.message);
    assert.ok(e.message.includes("list_users"), e.message);
    return true;
  });
});
