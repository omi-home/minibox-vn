import { mkdirSync, rmSync } from "node:fs";
import path from "node:path";

/**
 * prepareGoCoverage tạo thư mục coverage/ dưới root (go test không tự tạo),
 * xóa go.out cũ nếu còn, rồi trả đường dẫn tuyệt đối của coverage/go.out.
 * Các file khác trong coverage/ không bị đụng tới.
 * @param {string} root
 * @returns {string}
 */
export function prepareGoCoverage(root) {
  const dir = path.resolve(root, "coverage");
  mkdirSync(dir, { recursive: true });
  const file = path.join(dir, "go.out");
  rmSync(file, { force: true });
  return file;
}
