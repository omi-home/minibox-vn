import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");

test("frontend ghim pnpm và script gốc không gọi corepack", () => {
  const pkg = JSON.parse(readFileSync(path.join(root, "src", "frontend", "package.json"), "utf8"));
  assert.match(pkg.packageManager, /^pnpm@\d+\.\d+\.\d+$/);
  for (const [name, cmd] of Object.entries(pkg.scripts)) assert.ok(!cmd.includes("corepack"), `script ${name} gọi corepack`);
});
