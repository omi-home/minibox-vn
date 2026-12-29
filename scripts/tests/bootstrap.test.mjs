import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, stat, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { ensurePasswords, bootstrap, scramVerifier, secretsDirFromArgs, ROLES } from "../../database/bootstrap/run.mjs";

const tmp = () => mkdtemp(path.join(os.tmpdir(), "bootstrap-"));

test("env ngoài dev|staging|production bị từ chối", async () => {
  for (const env of ["prod", "", undefined, "dev; drop"]) {
    await assert.rejects(bootstrap(env, await tmp(), async () => 0), /env/);
  }
});

test("mật khẩu mới là 32 byte ngẫu nhiên base64url, quyền 600", async () => {
  const dir = await tmp();
  await ensurePasswords(dir, ["a_app", "b_app"]);
  const a = (await readFile(path.join(dir, "a_app.password"), "utf8")).trim();
  const b = (await readFile(path.join(dir, "b_app.password"), "utf8")).trim();
  assert.match(a, /^[A-Za-z0-9_-]{43}$/);
  assert.equal(Buffer.from(a, "base64url").length, 32);
  assert.notEqual(a, b);
  if (process.platform !== "win32") {
    assert.equal((await stat(path.join(dir, "a_app.password"))).mode & 0o777, 0o600);
  }
});

test("gọi lần hai không đổi file", async () => {
  const dir = await tmp();
  await ensurePasswords(dir, ["a_app"]);
  const first = await readFile(path.join(dir, "a_app.password"), "utf8");
  await ensurePasswords(dir, ["a_app"]);
  assert.equal(await readFile(path.join(dir, "a_app.password"), "utf8"), first);
});

test("SQL qua stdin chỉ chứa verifier SCRAM; mật khẩu rõ không có ở stdin lẫn tham số", async () => {
  const dir = await tmp();
  const calls = [];
  await bootstrap("dev", dir, async (args, input) => (calls.push({ args, input }), 0));
  assert.equal(ROLES.length, 24);
  assert.equal(calls.length, 1);
  const { args, input } = calls[0];
  assert.ok(args.includes("minibox-vn-dev-database-postgres"));
  for (const role of ROLES) {
    const pw = (await readFile(path.join(dir, `${role}.password`), "utf8")).trim();
    assert.ok(!input.includes(pw), `stdin chứa mật khẩu rõ của ${role}`);
    assert.match(input, new RegExp(`ALTER ROLE ${role} PASSWORD .SCRAM-SHA-256\\$4096:`));
    assert.ok(!args.join(" ").includes(pw));
  }
  assert.match(input, /CREATE SCHEMA IF NOT EXISTS extensions/);
});

test("psql lỗi thì bootstrap báo lỗi", async () => {
  await assert.rejects(bootstrap("dev", await tmp(), async () => 2), /psql/);
});

test("scramVerifier khớp vector RFC 7677", () => {
  assert.equal(
    scramVerifier("pencil", Buffer.from("W22ZaJ0SNY7soEsUEjb6gQ==", "base64")),
    "SCRAM-SHA-256$4096:W22ZaJ0SNY7soEsUEjb6gQ==$WG5d8oPm3OtcPnkdi4Uo7BkeZkBFzpcXkuLmtbsT4qY=:wfPLwcE6nTWhTAmQ7tl2KeoiWGPlZqQxSrmfPwDl2dU=",
  );
});

test("--secrets thiếu giá trị thì báo lỗi", () => {
  assert.throws(() => secretsDirFromArgs("dev", ["--secrets"]), /cần thư mục sau --secrets/);
  assert.throws(() => secretsDirFromArgs("dev", ["--secrets", "--x"]), /cần thư mục sau --secrets/);
  assert.equal(secretsDirFromArgs("dev", ["--secrets", "/x"]), "/x");
});

test("file mật khẩu rỗng hoặc ngắn bị từ chối, không gọi exec", async () => {
  for (const bad of ["", "\n", "ngan", "a".repeat(42)]) {
    const dir = await tmp();
    await ensurePasswords(dir, ROLES);
    await writeFile(path.join(dir, "farm_app.password"), bad);
    let called = false;
    await assert.rejects(
      bootstrap("dev", dir, async () => ((called = true), 0)),
      (e) => e.message.includes("farm_app.password") && !e.message.includes("ngan"),
    );
    assert.equal(called, false);
  }
});

test("container mặc định là minibox-vn-<env>-database-postgres", async () => {
  for (const env of ["dev", "staging", "production"]) {
    const calls = [];
    await bootstrap(env, await tmp(), async (args) => (calls.push(args), 0));
    assert.ok(calls[0].includes(`minibox-vn-${env}-database-postgres`), env);
  }
});

test("bootstrap nhận tên container khác mặc định", async () => {
  const calls = [];
  await bootstrap("dev", await tmp(), async (args) => (calls.push(args), 0), "minibox-vn-e2e-database-postgres");
  assert.ok(calls[0].includes("minibox-vn-e2e-database-postgres"));
  assert.ok(!calls[0].includes("minibox-vn-dev-database-postgres"));
});

test("bootstrap.sql đọc tham số extra services; luồng thật không đặt tham số", async () => {
  const sql = await readFile(new URL("../../database/bootstrap/bootstrap.sql", import.meta.url), "utf8");
  assert.match(sql, /minibox\.extra_services/);
  assert.match(sql, /string_to_array\(/);
  const run = await readFile(new URL("../../database/bootstrap/run.mjs", import.meta.url), "utf8");
  assert.ok(!run.includes("extra_services"), "run.mjs không được đặt minibox.extra_services");
});

test("tên container không hợp lệ bị từ chối, không gọi exec", async () => {
  for (const bad of ["", "-it", "a b", "../x"]) {
    let called = false;
    await assert.rejects(bootstrap("dev", await tmp(), async () => ((called = true), 0), bad), /container/);
    assert.equal(called, false);
  }
});
