import test from "node:test";
import assert from "node:assert/strict";
import { createPrivateKey } from "node:crypto";
import { mkdtemp, readdir, readFile, stat } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { ensureDevSecrets } from "../lib/devSecrets.mjs";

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
