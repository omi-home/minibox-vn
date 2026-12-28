import { createHmac } from "node:crypto";

/** Bảng chữ cái base32 (RFC 4648), khớp secret mà identity đưa cho ứng dụng xác thực. */
const BASE32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

/**
 * Mã TOTP (RFC 6238: SHA-1, 6 số, bước 30 giây), đóng vai ứng dụng xác thực trên điện thoại.
 * @param secret - Secret base32 như màn `/mfa/setup` hiện (cho phép khoảng trắng giữa các nhóm).
 * @param at - Thời điểm tính mã, mặc định bây giờ.
 * @returns Mã 6 chữ số.
 */
export function totp(secret: string, at: Date = new Date()): string {
  const bits = Array.from(secret.replace(/\s/g, ""), (c) => BASE32.indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((byte) => Number.parseInt(byte, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(at.getTime() / 30_000)));
  const mac = createHmac("sha1", key).update(counter).digest();
  const offset = mac.readUInt8(mac.length - 1) & 0x0f;
  return String((mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}
