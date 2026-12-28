import createClient from "openapi-fetch";
import type { paths } from "./bff-admin.gen.js";

/** Tùy chọn tạo client admin. */
export interface CreateAdminClientOptions {
  /** URL gốc của BFF admin, ví dụ `https://admin.example`. */
  baseUrl: string;
  /** Hàm `fetch` tùy chọn; mặc định dùng `fetch` toàn cục của môi trường. */
  fetch?: typeof fetch;
}

/** Client cho API `bff-admin`, sinh kiểu từ hợp đồng OpenAPI. */
export type AdminClient = ReturnType<typeof createAdminClient>;

/**
 * Tạo client gọi API `bff-admin`.
 *
 * @param options - URL gốc và hàm `fetch` tùy chọn.
 * @returns Client `openapi-fetch` đã gắn kiểu cho mọi đường dẫn của `bff-admin`.
 */
export function createAdminClient(options: CreateAdminClientOptions): ReturnType<
  typeof createClient<paths>
> {
  return createClient<paths>({
    baseUrl: options.baseUrl,
    fetch: options.fetch,
  });
}

/**
 * Đọc mã lỗi nghiệp vụ từ một problem (RFC 9457) của API.
 *
 * @param error - Giá trị trả về từ client hoặc bất kỳ giá trị lạ nào.
 * @returns Trường `code` nếu `error` là object có `code` dạng chuỗi, ngược lại `undefined`.
 */
export function problemCode(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null) {
    return undefined;
  }
  const code = (error as { code?: unknown }).code;
  return typeof code === "string" ? code : undefined;
}
