import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { GOLANGCI_VERSION, goLint } from "../lib/goLint.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");
const okOut = () => `golangci-lint has version ${GOLANGCI_VERSION} built with go1.27.4 from 4142a21e on 2026-12-09T12:11:09Z\n`;

function fakeRunner({ versionCode = 0, versionOut = "", lintCode = 0 } = {}) {
  const calls = [];
  const runner = async (cmd, args = [], opts = {}) => {
    calls.push({ cmd, args: [...args], cwd: opts.cwd });
    if (args.includes("--version")) {
      if (opts.onStdout && versionOut) opts.onStdout(versionOut);
      return versionCode;
    }
    if (args[0] === "run") return lintCode;
    return 0;
  };
  runner.calls = calls;
  return runner;
}

async function printed(fn) {
  const saved = { error: console.error, warn: console.warn, log: console.log };
  let text = "";
  const grab = (...a) => {
    text += a.join(" ") + "\n";
  };
  console.error = grab;
  console.warn = grab;
  console.log = grab;
  try {
    return { code: await fn(), text };
  } finally {
    console.error = saved.error;
    console.warn = saved.warn;
    console.log = saved.log;
  }
}

test("goLint thiếu golangci-lint trả 1 và in lệnh cài", async () => {
  const runner = fakeRunner({ versionCode: 1 });
  const { code, text } = await printed(() => goLint("/backend", runner));
  assert.equal(code, 1);
  assert.ok(
    text.includes(`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v${GOLANGCI_VERSION}`),
    text,
  );
  assert.equal(runner.calls.length, 1);
  assert.deepEqual(runner.calls[0].args, ["--version"]);
});

test("goLint khác bản ghim cảnh báo nhưng vẫn chạy lint", async () => {
  const runner = fakeRunner({
    versionOut: "golangci-lint has version 2.15.0 built with go1.27.4 from 4142a21e on 2026-12-09T12:11:09Z\n",
    lintCode: 0,
  });
  const { code, text } = await printed(() => goLint("/backend", runner));
  assert.equal(code, 0);
  assert.ok(text.includes("2.15.0") && text.includes(GOLANGCI_VERSION), text);
  assert.deepEqual(runner.calls.at(-1).args, ["run", "./..."]);
  assert.equal(runner.calls.at(-1).cwd, "/backend");
});

test("goLint trả đúng mã thoát khi lint hỏng", async () => {
  const runner = fakeRunner({ versionOut: okOut(), lintCode: 7 });
  const { code } = await printed(() => goLint("/backend", runner));
  assert.equal(code, 7);
});

test("goLint trả 0 khi lint đạt và không cảnh báo", async () => {
  const runner = fakeRunner({ versionOut: okOut(), lintCode: 0 });
  const { code, text } = await printed(() => goLint("/backend", runner));
  assert.equal(code, 0);
  assert.equal(text, "");
  assert.deepEqual(runner.calls.at(-1).args, ["run", "./..."]);
});

test("CI cài đúng bản golangci-lint đã ghim", () => {
  assert.equal(GOLANGCI_VERSION, "2.16.0");
  const ci = readFileSync(path.join(root, ".github/workflows/ci.yml"), "utf8");
  const archive = `golangci-lint-${GOLANGCI_VERSION}-linux-amd64.tar.gz`;
  assert.ok(ci.includes(archive), `ci.yml thiếu ${archive}`);
  assert.ok(ci.includes(`/v${GOLANGCI_VERSION}/`), `ci.yml thiếu URL phát hành v${GOLANGCI_VERSION}`);
  assert.ok(
    ci.includes("9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758"),
    "ci.yml thiếu SHA-256 của gói golangci-lint",
  );
  assert.ok(ci.includes("sha256sum"), "ci.yml thiếu bước kiểm SHA-256");
  assert.ok(
    ci.split("\n").some((l) => l.includes("golangci-lint") && l.includes("$GITHUB_PATH")),
    "ci.yml chưa đưa golangci-lint vào $GITHUB_PATH",
  );
  assert.ok(
    ci.indexOf(archive) < ci.indexOf("node scripts/test.mjs go"),
    "bước cài golangci-lint phải trước node scripts/test.mjs go",
  );
});
