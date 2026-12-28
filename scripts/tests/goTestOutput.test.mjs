import test from "node:test";
import assert from "node:assert/strict";
import { createGoTestReader } from "../lib/goTestOutput.mjs";

function ev(action, pkg, t, output) {
  const o = { Action: action, Package: pkg };
  if (t !== undefined) o.Test = t;
  if (output) o.Output = output;
  return JSON.stringify(o) + "\n";
}

function reader(deps) {
  const chunks = [];
  const r = createGoTestReader((s) => chunks.push(s), deps);
  return { r, text: () => chunks.join("") };
}

test("test đạt: không in gì thêm, đếm đủ test đạt", () => {
  const { r, text } = reader();
  r.push(ev("run", "p", "TestĐạt"));
  r.push(ev("output", "p", "TestĐạt", "=== RUN   TestĐạt\n"));
  r.push(ev("output", "p", "TestĐạt", "    x_test.go:3: log Ánh\n"));
  r.push(ev("output", "p", "TestĐạt", "--- PASS: TestĐạt (0.00s)\n"));
  r.push(ev("pass", "p", "TestĐạt"));
  r.push(ev("output", "p", undefined, "PASS\n"));
  r.push(ev("output", "p", undefined, "ok  \tp\t0.001s\n"));
  r.push(ev("pass", "p"));
  r.end();
  assert.equal(text(), "");
  assert.equal(r.count, 1);
});

test("test hỏng: in toàn bộ output của test, đếm test hỏng/router", () => {
  const { r, text } = reader();
  r.push(ev("run", "p", "TestHỏng"));
  r.push(ev("output", "p", "TestHỏng", "=== RUN   TestHỏng\n"));
  r.push(ev("output", "p", "TestHỏng", "    x_test.go:7: Đức không có quyền\n"));
  r.push(ev("output", "p", "TestHỏng", "--- FAIL: TestHỏng (0.00s)\n"));
  r.push(ev("fail", "p", "TestHỏng"));
  // Chưa có package fail vẫn phải đã in qua flush tại fail của test (assert trước fail của gói).
  assert.equal(text(), "=== RUN   TestHỏng\n    x_test.go:7: Đức không có quyền\n--- FAIL: TestHỏng (0.00s)\n");
  r.push(ev("fail", "p"));
  r.end();
  assert.equal(text(), "=== RUN   TestHỏng\n    x_test.go:7: Đức không có quyền\n--- FAIL: TestHỏng (0.00s)\n");
  assert.equal(r.count, 1);
});

test("test hỏng giữa hai test đạt: chỉ in của test hỏng", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestĐạtChung", "--- PASS: TestĐạtChung (0.00s)\n"));
  r.push(ev("pass", "p", "TestĐạtChung"));
  r.push(ev("output", "p", "TestHỏng", "    a_test.go:2: sai Ánh\n"));
  r.push(ev("output", "p", "TestHỏng", "--- FAIL: TestHỏng (0.00s)\n"));
  r.push(ev("fail", "p", "TestHỏng"));
  r.push(ev("output", "p", "TestĐạtCuối", "--- PASS: TestĐạtCuối (0.00s)\n"));
  r.push(ev("pass", "p", "TestĐạtCuối"));
  r.push(ev("fail", "p"));
  r.end();
  assert.equal(text(), "    a_test.go:2: sai Ánh\n--- FAIL: TestHỏng (0.00s)\n");
  assert.equal(r.count, 3);
});

test("subtest hỏng: output của parent và subtest con đều được in", () => {
  const { r, text } = reader();
  r.push(ev("run", "p", "TestParent"));
  r.push(ev("run", "p", "TestParent/sub"));
  r.push(ev("output", "p", "TestParent/sub", "    x_test.go:9: sub Đức hỏng\n"));
  r.push(ev("output", "p", "TestParent/sub", "--- FAIL: TestParent/sub (0.00s)\n"));
  r.push(ev("fail", "p", "TestParent/sub"));
  // parent fail sau con; parent tự hỏng nên output của nó in khi parent fail.
  r.push(ev("output", "p", "TestParent", "--- FAIL: TestParent (0.00s)\n"));
  r.push(ev("fail", "p", "TestParent"));
  r.push(ev("fail", "p"));
  r.end();
  assert.ok(text().includes("    x_test.go:9: sub Đức hỏng\n"), text());
  assert.ok(text().includes("--- FAIL: TestParent/sub (0.00s)\n"), text());
  assert.ok(text().includes("--- FAIL: TestParent (0.00s)\n"), text());
  assert.equal(r.count, 2);
});

test("subtest hỏng xuất hiện sau output của parent trước đó", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestParent", "=== RUN   TestParent\n"));
  r.push(ev("output", "p", "TestParent/sub", "    x_test.go:9: sub hỏng\n"));
  r.push(ev("fail", "p", "TestParent/sub"));
  r.push(ev("output", "p", "TestParent", "--- FAIL: TestParent (0.00s)\n"));
  r.push(ev("fail", "p", "TestParent"));
  r.push(ev("fail", "p"));
  r.end();
  // Parent chưa fail khi con fail → chỉ con in ngay; parent frame in khi parent fail.
  assert.ok(text().includes("    x_test.go:9: sub hỏng\n"), text());
  assert.ok(text().includes("--- FAIL: TestParent (0.00s)\n"), text());
  assert.equal(r.count, 2);
});

test("gói hỏng không có test hỏng (build-output): in output gói và build-output", () => {
  const { r, text } = reader();
  r.push('{"ImportPath":"sample [sample.test]","Action":"build-output","Output":"# sample [sample.test]\\n"}' + "\n");
  r.push('{"ImportPath":"sample [sample.test]","Action":"build-output","Output":"./x_test.go:3:32: undefined: thing\\n"}' + "\n");
  r.push('{"ImportPath":"sample [sample.test]","Action":"build-fail"}' + "\n");
  r.push(ev("output", "p", undefined, "FAIL\tp [build failed]\n"));
  r.push(ev("fail", "p"));
  r.end();
  assert.ok(text().includes("# sample [sample.test]\n"), text());
  assert.ok(text().includes("./x_test.go:3:32: undefined: thing\n"), text());
  assert.ok(text().includes("FAIL\tp [build failed]\n"), text());
  assert.equal(r.count, 0);
});

test("gói hỏng không test hỏng khi panic/timeout: in output chưa in của gói", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestSlow", "panic: test timed out after 1s\n"));
  r.push(ev("output", "p", undefined, "FAIL\tp\t1.005s\n"));
  r.push(ev("fail", "p"));
  r.end();
  // TestSlow không fail riêng (timeout) → gói fail in phần lưu của test đó.
  assert.ok(text().includes("panic: test timed out after 1s\n"), text());
  assert.ok(text().includes("FAIL\tp\t1.005s\n"), text());
});

test("dòng JSON bị cắt giữa hai chunk", () => {
  const { r, text } = reader();
  const full = ev("output", "p", "TestHỏng", "    x_test.go:7: Đức hỏng\n") +
    ev("output", "p", "TestHỏng", "--- FAIL: TestHỏng (0.00s)\n") +
    ev("fail", "p", "TestHỏng") +
    ev("fail", "p");
  const mid = Math.floor(full.length / 2);
  r.push(full.slice(0, mid));
  r.push(full.slice(mid));
  r.end();
  assert.equal(text(), "    x_test.go:7: Đức hỏng\n--- FAIL: TestHỏng (0.00s)\n");
  assert.equal(r.count, 1);
});

test("chunk cắt đúng giữa một dòng JSON và phần thừa ở end()", () => {
  const { r, text } = reader();
  const a = ev("output", "p", "TestHỏng", "    x_test.go:7: bị cắt\n");
  const b = ev("fail", "p", "TestHỏng");
  r.push(a.slice(0, 10));
  r.push(a.slice(10) + b.slice(0, 5));
  r.push(b.slice(5));
  // Chưa end: fail đã tới → đã in
  assert.ok(text().includes("    x_test.go:7: bị cắt\n"), text());
  r.end();
  assert.equal(r.count, 1);
});

test("dòng không phải JSON đi thẳng ra write", () => {
  const { r, text } = reader();
  r.push("không phải json Đức Ánh\n");
  r.push('{"Action":"run","Package":"p","Test":"TestHỏng"}\n');
  r.push("dòng lạ thứ hai\n");
  r.push(ev("output", "p", "TestHỏng", "    x_test.go:1: vẫn hỏng\n"));
  r.push(ev("fail", "p", "TestHỏng"));
  r.end();
  // Dòng không JSON đi thẳng ngay, kể cả trước test fail.
  assert.equal(text(), "không phải json Đức Ánh\n" + "dòng lạ thứ hai\n" + "    x_test.go:1: vẫn hỏng\n");
});

test("dòng thừa ở end() được xử lý như dòng cuối: không JSON thì đi thẳng", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestĐạt", "log đạt\n"));
  r.push(ev("pass", "p", "TestĐạt"));
  // Phần thừa không có newline kết thúc và không parse được
  r.push("phần thừa Ánh");
  assert.equal(text(), "");
  r.end();
  assert.equal(text(), "phần thừa Ánh\n");
  assert.equal(r.count, 1);

  const r2 = reader();
  r2.r.push("dòng lạ ở end\n");
  r2.r.end();
  assert.equal(r2.text(), "dòng lạ ở end\n");
});

test("end() vẫn xử lý dòng JSON cuối không có newline", () => {
  const { r, text } = reader();
  const line = ev("output", "p", "TestHỏng", "    x_test.go:5: cuối hỏng\n").trimEnd();
  const fail = ev("fail", "p", "TestHỏng").trimEnd();
  r.push(line + "\n" + fail);
  assert.equal(text(), "");
  r.end();
  assert.equal(text(), "    x_test.go:5: cuối hỏng\n");
  assert.equal(r.count, 1);
});

test("gói đạt không in output gói", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestOk", "log ok\n"));
  r.push(ev("pass", "p", "TestOk"));
  r.push(ev("output", "p", undefined, "ok  \tp\t0.001s\n"));
  r.push(ev("pass", "p"));
  r.end();
  assert.equal(text(), "");
  assert.equal(r.count, 1);
});

test("hai package fail độc lập, output không trộn", () => {
  const { r, text } = reader();
  r.push(ev("output", "a", "TestHỏng", "    a_test.go:1: lỗi a Ánh\n"));
  r.push(ev("output", "b", "TestHỏng", "    b_test.go:2: lỗi b Đức\n"));
  r.push(ev("fail", "a", "TestHỏng"));
  r.push(ev("fail", "b", "TestHỏng"));
  r.push(ev("fail", "a"));
  r.push(ev("fail", "b"));
  r.end();
  // Thứ tự in: a ngay khi fail, b khi fail của nó.
  assert.equal(text(), "    a_test.go:1: lỗi a Ánh\n    b_test.go:2: lỗi b Đức\n");
  assert.equal(r.count, 2);
});

test("test hỏng hai lần cùng tên trong cùng package: không trùng output đã in", () => {
  const { r, text } = reader();
  // -count=2 phát lại cùng test
  r.push(ev("run", "p", "TestLặp"));
  r.push(ev("output", "p", "TestLặp", "    x_test.go:1: lần một Ánh\n"));
  r.push(ev("fail", "p", "TestLặp"));
  r.push(ev("run", "p", "TestLặp"));
  r.push(ev("output", "p", "TestLặp", "    x_test.go:2: lần hai Đức\n"));
  r.push(ev("fail", "p", "TestLặp"));
  r.push(ev("fail", "p"));
  r.end();
  assert.equal(text(), "    x_test.go:1: lần một Ánh\n    x_test.go:2: lần hai Đức\n");
  assert.equal(r.count, 2);
});

test("skip khi gói hỏng: dòng --- SKIP không được in", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestBỏ", "--- SKIP: TestBỏ (0.00s)\n"));
  r.push(ev("skip", "p", "TestBỏ"));
  r.push(ev("output", "p", "TestHỏngKhác", "    x_test.go:4: hỏng Ánh\n"));
  r.push(ev("fail", "p", "TestHỏngKhác"));
  r.push(ev("fail", "p"));
  r.end();
  assert.ok(!text().includes("--- SKIP"), text());
  assert.ok(text().includes("    x_test.go:4: hỏng Ánh\n"), text());
  assert.equal(r.count, 1);
});

test("dòng null đi thẳng ra write như dòng không phải JSON", () => {
  const { r, text } = reader();
  r.push("null\n");
  r.push(ev("output", "p", "TestHỏng", "    x_test.go:1: vẫn hỏng Đức\n"));
  r.push(ev("fail", "p", "TestHỏng"));
  r.end();
  assert.equal(text(), "null\n    x_test.go:1: vẫn hỏng Đức\n");
});

test("bật tùy chọn in test đạt: một dòng cho test đạt, gồm subtest, không lẫn log của test", () => {
  const { r, text } = reader({ printPass: true });
  r.push(ev("run", "p", "TestĐạt"));
  r.push(ev("output", "p", "TestĐạt", "=== RUN   TestĐạt\n"));
  r.push(ev("output", "p", "TestĐạt", "    x_test.go:3: log Ánh\n"));
  r.push(ev("run", "p", "TestĐạt/sub"));
  r.push(ev("output", "p", "TestĐạt/sub", "--- PASS: TestĐạt/sub (0.01s)\n"));
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestĐạt/sub", Elapsed: 0.01 }) + "\n");
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestĐạt", Elapsed: 0.02 }) + "\n");
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestNhanh", Elapsed: 0 }) + "\n");
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestX" }) + "\n");
  r.end();
  assert.equal(text(), "PASS p TestĐạt/sub (0.01s)\nPASS p TestĐạt (0.02s)\nPASS p TestNhanh (0s)\nPASS p TestX\n");
  assert.equal(r.count, 4);
});

test("bật tùy chọn in test đạt: test bị bỏ qua in một dòng riêng, đếm chỉ test đạt+hỏng", () => {
  const { r, text } = reader({ printPass: true });
  r.push(ev("output", "p", "TestBỏ", "--- SKIP: TestBỏ (0.00s)\n"));
  r.push(JSON.stringify({ Action: "skip", Package: "p", Test: "TestBỏ", Elapsed: 0.005 }) + "\n");
  r.push(ev("output", "p", "TestĐạt", "--- PASS: TestĐạt (0.00s)\n"));
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestĐạt", Elapsed: 0.03 }) + "\n");
  r.end();
  assert.equal(text(), "SKIP p TestBỏ (0.005s)\nPASS p TestĐạt (0.03s)\n");
  // skip không tăng count: assertRan vẫn dựa trên pass/fail như cũ.
  assert.equal(r.count, 1);
});

test("tắt tùy chọn in test đạt (mặc định): output không đổi, skip không in thêm", () => {
  const { r, text } = reader();
  r.push(ev("output", "p", "TestĐạt", "--- PASS: TestĐạt (0.00s)\n"));
  r.push(JSON.stringify({ Action: "pass", Package: "p", Test: "TestĐạt", Elapsed: 0.03 }) + "\n");
  r.push(ev("output", "p", "TestBỏ", "--- SKIP: TestBỏ (0.00s)\n"));
  r.push(JSON.stringify({ Action: "skip", Package: "p", Test: "TestBỏ", Elapsed: 0.005 }) + "\n");
  r.push(ev("output", "p", "TestHỏng", "    x_test.go:1: vẫn hỏng Đức\n"));
  r.push(JSON.stringify({ Action: "fail", Package: "p", Test: "TestHỏng", Elapsed: 0.04 }) + "\n");
  r.end();
  assert.equal(text(), "    x_test.go:1: vẫn hỏng Đức\n");
  assert.equal(r.count, 2);
});

test("hết test fail vẫn giữ count đúng kể cả khi package fail", () => {
  const { r, text } = reader();
  r.push(ev("fail", "p", "TestHỏngKhôngOutput"));
  r.push(ev("fail", "p"));
  r.end();
  assert.equal(text(), "");
  assert.equal(r.count, 1);
});
