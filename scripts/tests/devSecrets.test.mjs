import test from "node:test";
import assert from "node:assert/strict";
import { createPrivateKey } from "node:crypto";
import { mkdtemp, readdir, readFile, rm, stat, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { RABBITMQ_HOST, RABBITMQ_SERVICES, ensureDevSecrets } from "../lib/devSecrets.mjs";

const tmp = () => mkdtemp(path.join(os.tmpdir(), "devsecrets-"));
const read = (dir, name) => readFile(path.join(dir, name), "utf8");

test("JWT_SIGNING_KEY là PEM EC P-256", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const pem = await read(dir, "JWT_SIGNING_KEY");
  assert.match(pem, /^-----BEGIN PRIVATE KEY-----\n/);
  const key = createPrivateKey(pem);
  assert.equal(key.asymmetricKeyType, "ec");
  assert.equal(key.asymmetricKeyDetails.namedCurve, "prime256v1");
});

test("ADMIN_SESSION_KEY giải base64 đủ 32 byte", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const raw = (await read(dir, "ADMIN_SESSION_KEY")).trim();
  assert.match(raw, /^[A-Za-z0-9+/]+=*$/);
  assert.equal(Buffer.from(raw, "base64").length, 32);
});

test("MFA_ENCRYPTION_KEY giải base64 đủ 32 byte", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const raw = (await read(dir, "MFA_ENCRYPTION_KEY")).trim();
  assert.match(raw, /^[A-Za-z0-9+/]+=*$/);
  assert.equal(Buffer.from(raw, "base64").length, 32);
});

test("MFA_ENCRYPTION_KEY giữ nguyên khi chạy lần hai", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const before = await read(dir, "MFA_ENCRYPTION_KEY");
  await ensureDevSecrets(dir);
  assert.equal(await read(dir, "MFA_ENCRYPTION_KEY"), before);
});

test("có mật khẩu role, mật khẩu postgres và DATABASE_URL của identity", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const app = (await read(dir, "identity_app.password")).trim();
  assert.equal((await read(dir, "identity.DATABASE_URL")).trim(), `postgres://identity_app:${app}@database-postgres:5432/minibox`);
  assert.equal(Buffer.from((await read(dir, "POSTGRES_PASSWORD")).trim(), "base64url").length, 32);
});

test("gọi lần hai không đổi file nào", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const names = (await readdir(dir)).sort();
  const before = await Promise.all(names.map((n) => read(dir, n)));
  await ensureDevSecrets(dir);
  assert.deepEqual((await readdir(dir)).sort(), names);
  assert.deepEqual(await Promise.all(names.map((n) => read(dir, n))), before);
});

test("thư mục secret chỉ chủ sở hữu vào được", { skip: process.platform === "win32" }, async () => {
  const dir = path.join(await tmp(), "secrets");
  await ensureDevSecrets(dir);
  assert.equal((await stat(dir)).mode & 0o777, 0o700);
});

test("có đủ file RabbitMQ, mật khẩu khác nhau và đúng dạng URL", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  assert.deepEqual(RABBITMQ_SERVICES, ["identity"]);
  assert.equal(RABBITMQ_HOST, "infra-rabbitmq:5672");
  const admin = (await read(dir, "rabbitmq.admin.password")).trim();
  const identity = (await read(dir, "rabbitmq.identity.password")).trim();
  assert.notEqual(admin, identity);
  assert.equal(Buffer.from(admin, "base64url").length, 32);
  assert.equal(Buffer.from(identity, "base64url").length, 32);
  assert.match(admin, /^[A-Za-z0-9_-]+=*$/);
  assert.match(identity, /^[A-Za-z0-9_-]+=*$/);
  assert.equal((await read(dir, "identity.RABBITMQ_URL")).trim(), `amqp://identity:${identity}@infra-rabbitmq:5672/`);
});

test("gọi lần hai không đổi file RabbitMQ", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const names = ["rabbitmq.admin.password", "rabbitmq.identity.password", "identity.RABBITMQ_URL"];
  const before = await Promise.all(names.map((n) => read(dir, n)));
  await ensureDevSecrets(dir);
  assert.deepEqual(await Promise.all(names.map((n) => read(dir, n))), before);
});

test("xóa RABBITMQ_URL rồi gọi lại tạo đúng mật khẩu cũ", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const before = await read(dir, "identity.RABBITMQ_URL");
  await rm(path.join(dir, "identity.RABBITMQ_URL"));
  await ensureDevSecrets(dir);
  assert.equal(await read(dir, "identity.RABBITMQ_URL"), before);
});

test("RABBITMQ_URL sai được ghi lại đúng mật khẩu hiện có, mật khẩu không đổi", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const passwordBefore = await read(dir, "rabbitmq.identity.password");
  await writeFile(path.join(dir, "identity.RABBITMQ_URL"), "amqp://identity:mat-khau-cu@host-cu:5672/\n");
  await ensureDevSecrets(dir);
  const identity = passwordBefore.trim();
  assert.equal((await read(dir, "identity.RABBITMQ_URL")).trim(), `amqp://identity:${identity}@infra-rabbitmq:5672/`);
  assert.equal(await read(dir, "rabbitmq.identity.password"), passwordBefore);
});

test("thư mục secret của bản L2 chỉ thêm file RabbitMQ, giữ nguyên file cũ", async () => {
  const dir = await tmp();
  await ensureDevSecrets(dir);
  const before = new Map();
  for (const n of await readdir(dir)) before.set(n, await read(dir, n));
  for (const n of ["rabbitmq.admin.password", "rabbitmq.identity.password", "identity.RABBITMQ_URL"]) {
    await rm(path.join(dir, n));
  }
  await ensureDevSecrets(dir);
  for (const [n, content] of before) {
    if (n.startsWith("rabbitmq.") || n.endsWith(".RABBITMQ_URL")) continue;
    assert.equal(await read(dir, n), content, n);
  }
  const identity = (await read(dir, "rabbitmq.identity.password")).trim();
  assert.equal(Buffer.from((await read(dir, "rabbitmq.admin.password")).trim(), "base64url").length, 32);
  assert.equal(Buffer.from(identity, "base64url").length, 32);
  assert.equal((await read(dir, "identity.RABBITMQ_URL")).trim(), `amqp://identity:${identity}@infra-rabbitmq:5672/`);
});
