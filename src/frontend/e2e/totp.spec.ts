import { expect, test } from "@playwright/test";
import { totp } from "./totp";

/** Khóa base32 của vector SHA-1 trong RFC 6238 (chuỗi ASCII `12345678901234567890`). */
const SECRET = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ";

/** Cùng khóa, viết thành nhóm cách nhau bằng khoảng trắng như `/mfa/setup` hiện. */
const GROUPED = "GEZD GNBV GY3T QOJQ GEZD GNBV GY3T QOJQ";

/** Thời điểm (giây) và 6 số cuối của mã trong phụ lục B của RFC 6238. */
const VECTORS = [
  [59, "287082"],
  [1_111_111_109, "081804"],
  [20_000_000_000, "353130"],
] as const;

for (const [seconds, code] of VECTORS) {
  test(`totp ở t=${seconds}s khớp vector RFC 6238`, () => {
    const at = new Date(seconds * 1000);
    expect(totp(SECRET, at)).toBe(code);
    expect(totp(GROUPED, at)).toBe(code);
  });
}
