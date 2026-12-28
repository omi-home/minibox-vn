import { run } from "./run.mjs";

/** Bản golangci-lint đã ghim cho kiểm tra Go. */
export const GOLANGCI_VERSION = "2.16.0";

const installCmd = `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v${GOLANGCI_VERSION}`;

/**
 * goLint chạy `golangci-lint run ./...` trong cwd. Thiếu công cụ thì trả 1
 * và in lệnh cài; có nhưng khác bản đã ghim thì cảnh báo rồi vẫn chạy lint.
 * @param {string} cwd
 * @param {typeof run} [runner]
 * @returns {Promise<number>} mã thoát của lint, hoặc 1 khi thiếu công cụ
 */
export async function goLint(cwd, runner = run) {
  let out = "";
  const code = await runner("golangci-lint", ["--version"], {
    cwd,
    onStdout: (s) => {
      out += s;
    },
  });
  if (code !== 0) {
    console.error(`thiếu golangci-lint ${GOLANGCI_VERSION}, cài bằng: ${installCmd}`);
    return 1;
  }
  const found = out.match(/version\s+(\S+)/)?.[1] ?? "?";
  if (found !== GOLANGCI_VERSION) {
    console.error(
      `cảnh báo: golangci-lint ${found} khác bản đã ghim ${GOLANGCI_VERSION}, vẫn chạy lint`,
    );
  }
  return runner("golangci-lint", ["run", "./..."], { cwd });
}
