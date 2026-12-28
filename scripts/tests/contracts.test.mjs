import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { checkBreaking } from "../contracts.mjs";

const dir = mkdtempSync(path.join(tmpdir(), "contracts-test-"));

function spec(name, { version = "1.0.0", required = ["a", "b"], props = ["a", "b"] } = {}) {
  const properties = props.map((p) => `                  ${p}: {type: string}`).join("\n");
  const file = path.join(dir, name);
  writeFileSync(
    file,
    `openapi: 3.1.0
info: {title: t, version: ${version}}
paths:
  /x:
    get:
      operationId: getX
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [${required.join(", ")}]
                properties:
${properties}
`,
  );
  return file;
}

test("bỏ trường response bắt buộc là thay đổi phá vỡ", async () => {
  const base = spec("base1.yaml");
  const head = spec("head1.yaml", { required: ["a"], props: ["a"] });
  assert.notEqual((await checkBreaking(base, head)).length, 0);
});

test("tăng major thì không bị chặn", async () => {
  const base = spec("base2.yaml");
  const head = spec("head2.yaml", { version: "2.0.0", required: ["a"], props: ["a"] });
  assert.deepEqual(await checkBreaking(base, head), []);
});

test("thêm trường tùy chọn không phá vỡ", async () => {
  const base = spec("base3.yaml");
  const head = spec("head3.yaml", { props: ["a", "b", "c"] });
  assert.deepEqual(await checkBreaking(base, head), []);
});

test("chưa có bản cũ thì không có gì để so", async () => {
  assert.deepEqual(await checkBreaking(null, spec("head4.yaml")), []);
});
