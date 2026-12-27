/** Thời gian tối đa chờ BFF trả lời; quá hạn coi như BFF lỗi (trang báo lỗi, không đăng xuất). */
const BFF_TIMEOUT_MS = 3000;

/**
 * Gọi `GET /api/session` của bff-admin, không cache.
 *
 * @param bff - URL nội bộ của bff-admin.
 * @param cookie - Header `Cookie` của request trình duyệt.
 * @returns Response thô của BFF.
 * @throws Error khi lỗi mạng hoặc quá hạn chờ.
 */
export function fetchSession(bff: string, cookie: string): Promise<Response> {
  return fetch(new URL("/api/session", bff), { headers: { cookie }, cache: "no-store", signal: AbortSignal.timeout(BFF_TIMEOUT_MS) });
}
