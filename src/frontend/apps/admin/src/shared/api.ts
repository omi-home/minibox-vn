import { type AdminClient, createAdminClient, problemCode } from "@minibox/api-clients";
import { messages } from "./messages";

/**
 * Client gọi API từ trình duyệt, cùng origin với trang admin.
 *
 * @returns Client `openapi-fetch` đã gắn kiểu cho mọi đường dẫn của `bff-admin`.
 */
export function api(): AdminClient {
  return createAdminClient({ baseUrl: window.location.origin });
}

/**
 * Câu tiếng Việt của một lỗi API, theo mã lỗi trong Problem.
 *
 * @param error - Lỗi từ client (`{ data, error, response }`) hoặc lỗi mạng; không có mã lỗi thì trả câu chung.
 * @param response - Response của lần gọi lỗi; chỉ dùng khi mã lỗi là `too_many_attempts` để đọc `Retry-After`.
 * @returns Câu trong `messages.errors` theo mã lỗi, hoặc câu hệ thống tạm thời gián đoạn khi mã lạ hay mất mạng.
 */
export function errorText(error: unknown, response?: Response): string {
  const code = problemCode(error);
  if (code === "too_many_attempts") {
    return messages.errors.too_many_attempts(waitMinutes(response));
  }
  if (code !== undefined) {
    const text = messages.errors[code as keyof typeof messages.errors];
    if (typeof text === "string") return text;
  }
  return messages.auth.unavailable;
}

/**
 * Số phút chờ từ header `Retry-After` (giây), làm tròn lên.
 *
 * @param response - Response lỗi; vắng mặt hoặc header không hợp lệ thì trả `undefined`.
 * @returns Số phút chờ ít nhất 1, hoặc `undefined` khi không đọc được thời gian chờ.
 */
function waitMinutes(response?: Response): number | undefined {
  const raw = response?.headers.get("Retry-After");
  const seconds = raw === null || raw === undefined ? Number.NaN : Number(raw);
  if (!Number.isFinite(seconds) || seconds <= 0) return undefined;
  return Math.max(1, Math.ceil(seconds / 60));
}
