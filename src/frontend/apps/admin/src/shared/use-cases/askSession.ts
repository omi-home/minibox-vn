import { fetchSession } from "@/shared/api/sessionApi";

/** Trạng thái phiên proxy cần để chọn trang; `unknown` khi BFF không trả lời. */
export type SessionState = "anonymous" | "signed_in" | "mfa_required" | "mfa_setup_required" | "unknown";

/**
 * Hỏi bff-admin phiên của request (BFF làm mới token nếu sắp hết hạn).
 *
 * @param bff - URL nội bộ của bff-admin.
 * @param cookie - Header `Cookie` của request trình duyệt.
 * @returns Trạng thái phiên (`unknown` = BFF lỗi hoặc không trả lời) và các header `Set-Cookie` cần chuyển cho trình duyệt.
 */
export async function askSession(bff: string, cookie: string): Promise<{ state: SessionState; setCookies: string[] }> {
  try {
    const response = await fetchSession(bff, cookie);
    const setCookies = response.headers.getSetCookie();
    if (!response.ok) return { state: "unknown", setCookies };
    const body = (await response.json()) as { state?: string };
    const state =
      body.state === "signed_in" || body.state === "anonymous" || body.state === "mfa_required" || body.state === "mfa_setup_required"
        ? body.state
        : "unknown";
    return { state, setCookies };
  } catch {
    return { state: "unknown", setCookies: [] };
  }
}
