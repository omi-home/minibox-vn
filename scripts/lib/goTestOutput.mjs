/**
 * createGoTestReader đọc stdout của `go test -json` theo từng chunk và chỉ
 * in output của test hỏng (gồm `file.go:dòng` và thông báo), hoặc output của
 * gói khi gói hỏng mà không có test hỏng riêng (lỗi biên dịch, panic, hết giờ).
 * Test đạt không in gì thêm. `count` đếm số test đã chạy xong (pass/fail cấp test).
 * @param {(s: string) => void} write
 * @returns {{ push: (chunk: string) => void, end: () => void, count: number }}
 */
export function createGoTestReader(write) {
  let buf = "";
  let count = 0;
  // Output đang giữ, khóa theo `${Package}\u0000${Test}` hoặc `${Package}` cho cấp gói.
  const held = new Map();
  // Test đã fail: output tới muộn (vd frame của test cha sau khi con fail) in thẳng luôn.
  const failed = new Set();

  const hold = (key, out) => {
    if (!held.has(key)) held.set(key, []);
    held.get(key).push(out);
  };

  const flush = (key) => {
    const lines = held.get(key);
    if (lines) {
      write(lines.join(""));
      held.delete(key);
    }
  };

  const feed = (line) => {
    if (!line) return;
    let ev;
    try {
      ev = JSON.parse(line);
    } catch {
      // Dòng không phải JSON: in thẳng như bản cũ.
      write(line + "\n");
      return;
    }
    if (ev.Action === "output") {
      const out = ev.Output ?? "";
      const key = ev.Test ? ev.Package + "\u0000" + ev.Test : ev.Package;
      if (ev.Test && failed.has(key)) write(out);
      else hold(key, out);
      return;
    }
    if (ev.Action === "build-output") {
      // Lỗi biên dịch của gói: in thẳng ngay khi nhận.
      write(ev.Output ?? "");
      return;
    }
    if (ev.Action === "fail" && ev.Test) {
      count++;
      failed.add(ev.Package + "\u0000" + ev.Test);
      flush(ev.Package + "\u0000" + ev.Test);
      // Test con hỏng thì test cha cũng hỏng: in luôn phần đang giữ của cha.
      let t = ev.Test;
      while (t.includes("/")) {
        t = t.slice(0, t.lastIndexOf("/"));
        flush(ev.Package + "\u0000" + t);
      }
      return;
    }
    if (ev.Action === "fail") {
      // Gói hỏng mà test con chưa fail riêng (panic, hết giờ, build hỏng):
      // in mọi output còn giữ của gói, gồm output cấp gói.
      for (const key of [...held.keys()]) {
        if (key === ev.Package || key.startsWith(ev.Package + "\u0000")) flush(key);
      }
      return;
    }
    if (ev.Action === "pass" || ev.Action === "skip") {
      if (ev.Test) {
        held.delete(ev.Package + "\u0000" + ev.Test);
        if (ev.Action === "pass") count++;
      } else if (ev.Action === "pass") {
        held.delete(ev.Package);
      }
    }
    // Các action còn lại (run, start, build-fail, pause, cont): không in.
  };

  return {
    get count() {
      return count;
    },
    push(chunk) {
      buf += chunk;
      const lines = buf.split("\n");
      buf = lines.pop();
      for (const line of lines) feed(line);
    },
    end() {
      if (buf) {
        feed(buf);
        buf = "";
      }
    },
  };
}
