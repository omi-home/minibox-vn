import { type NextRequest, NextResponse } from "next/server";
import { securityHeaders } from "./shared/model/security";
import { askSession, type SessionState } from "@/shared/use-cases/askSession";

/** Tên cookie phiên do bff-admin đặt (mã hoá, Next không đọc được nội dung). */
const SESSION_COOKIE = "__Host-minibox_admin";

/**
 * Chọn trang phải chuyển tới theo trạng thái phiên: chưa đăng nhập vào trang khác `/login`, `/activate` → `/login`;
 * đã qua MFA vào `/login` hoặc `/mfa` → `/` (được ở lại `/mfa/setup` để xem mã khôi phục); chưa qua MFA thì về
 * `/mfa` (đã bật MFA) hoặc `/mfa/setup` (chưa bật) trừ đúng trang đích và `/activate`. `/api/*` do BFF tự trả lỗi.
 *
 * @param path - Đường dẫn của request.
 * @param state - Trạng thái phiên.
 * @returns Đường dẫn cần chuyển tới, hoặc `undefined` nếu được vào.
 */
export function gate(path: string, state: SessionState): string | undefined {
  if (state === "unknown" || path === "/activate" || path.startsWith("/api/")) return undefined;
  if (state === "mfa_required") return path === "/mfa" ? undefined : "/mfa";
  if (state === "mfa_setup_required") return path === "/mfa/setup" ? undefined : "/mfa/setup";
  if (state === "signed_in") return path === "/login" || path === "/mfa" ? "/" : undefined;
  return path === "/login" ? undefined : "/login";
}

/**
 * Lấy giá trị cookie phiên trong các header `Set-Cookie` của BFF.
 *
 * @param setCookies - Header `Set-Cookie` của response.
 * @returns Giá trị mới; `""` khi BFF xoá cookie; `undefined` khi BFF không đổi cookie.
 */
export function sessionCookieOf(setCookies: string[]): string | undefined {
  for (const header of setCookies) {
    const [pair = ""] = header.split(";");
    const at = pair.indexOf("=");
    if (pair.slice(0, at).trim() === SESSION_COOKIE) return /max-age=0|max-age=-/i.test(header) ? "" : pair.slice(at + 1).trim();
  }
  return undefined;
}

/**
 * Trước mỗi trang: gắn header bảo mật với nonce CSP mới (đưa cả vào header request để Next gắn nonce cho script);
 * hỏi bff-admin phiên (BFF có thể xoay token và trả cookie mới, chuyển cho trình duyệt và cho chính request này);
 * rồi chuyển trang theo {@link gate}. BFF lỗi thì không chuyển trang (trang tự báo lỗi), tránh đăng xuất oan.
 * `/api/*` được chuyển thẳng tới bff-admin, giữ nguyên `Origin`, `Cookie` và `Set-Cookie`.
 *
 * @param request - Request tới app admin.
 * @returns Response tiếp tục xử lý, chuyển trang hoặc chuyển tiếp tới BFF.
 */
export async function proxy(request: NextRequest) {
  const path = request.nextUrl.pathname;
  const bff = process.env.BFF_ADMIN_URL;
  if (path.startsWith("/api/")) return bff ? NextResponse.rewrite(new URL(path + request.nextUrl.search, bff)) : NextResponse.next();
  const headers = securityHeaders(Buffer.from(crypto.getRandomValues(new Uint8Array(16))).toString("base64"), process.env.NODE_ENV === "development");
  request.headers.set("content-security-policy", headers["Content-Security-Policy"]!);
  const { state, setCookies } = bff ? await askSession(bff, request.headers.get("cookie") ?? "") : { state: "unknown" as const, setCookies: [] };
  const renewed = sessionCookieOf(setCookies);
  if (renewed) request.cookies.set(SESSION_COOKIE, renewed);
  else if (renewed === "") request.cookies.delete(SESSION_COOKIE);
  const target = gate(path, state);
  const response = target ? NextResponse.redirect(new URL(target, request.url)) : NextResponse.next({ request: { headers: request.headers } });
  for (const cookie of setCookies) response.headers.append("set-cookie", cookie);
  for (const [name, value] of Object.entries(headers)) response.headers.set(name, value);
  return response;
}

/** Bỏ qua file tĩnh của Next và favicon (`app/icon.svg`) và `robots.txt`, để khách chưa đăng nhập vẫn tải được. */
export const config = { matcher: ["/((?!_next/static|_next/image|favicon.ico|icon.svg|robots.txt).*)"] };
