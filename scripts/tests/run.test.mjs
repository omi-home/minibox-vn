import test from "node:test";
import assert from "node:assert/strict";
import { run, assertRan, resolveCommand } from "../lib/run.mjs";

test("assertRan báo lỗi khi không có test", () => {
  assert.throws(() => assertRan("go", 0), /không có test nào/);
  assert.doesNotThrow(() => assertRan("go", 1));
});

test("run trả mã thoát và không qua shell", async () => {
  assert.equal(await run(process.execPath, ["-e", "process.exit(3)"]), 3);
  let out = "";
  const code = await run(process.execPath, ["-e", "console.log(process.argv[1])", "a b;c"], {
    onStdout: (s) => (out += s),
  });
  assert.equal(code, 0);
  assert.equal(out.trim(), "a b;c");
});

test("run trả 1 khi không tìm thấy lệnh", async () => {
  assert.equal(await run("lenh-khong-ton-tai-xyz", [], { onStdout: () => {} }), 1);
});

test("resolveCommand dùng corepack khi thiếu pnpm", () => {
  assert.deepEqual(resolveCommand("pnpm", ["i"], () => false), ["corepack", ["pnpm", "i"]]);
  assert.deepEqual(resolveCommand("pnpm", ["i"], () => true), ["pnpm", ["i"]]);
  assert.deepEqual(resolveCommand("go", ["vet"], () => false), ["go", ["vet"]]);
});
