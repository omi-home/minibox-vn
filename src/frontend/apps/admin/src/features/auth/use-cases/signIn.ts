import { errorText } from "@/shared/model/errorText";
import { messages } from "@/shared/model/messages";
import { postLogin } from "../api/authApi";

/** Mã lỗi của BFF khi email hoặc mật khẩu sai (`code` trong ProblemDetails). */
const INVALID_CREDENTIALS = "invalid_credentials";

/** Mã lỗi của BFF khi bị tạm dừng vì sai quá nhiều lần (`code` trong ProblemDetails). */
const TOO_MANY_ATTEMPTS = "too_many_attempts";

/**
 * Số giây chờ từ header `Retry-After`; vắng mặt hay không hợp lệ thì chờ một phút.
 *
 * @param response - Response lỗi 429.
 * @returns Số giây khóa gửi, ít nhất 1.
 */
const waitSeconds = (response: Response): number => {
  const seconds = Number(response.headers.get("Retry-After"));
  return Number.isFinite(seconds) && seconds > 0 ? seconds : 60;
};

/** Kết quả đăng nhập: thành công, bị tạm dừng (kèm số giây chờ), hoặc câu lỗi để hiện. */
export type SignInResult = { ok: true } | { lockout: { text: string; seconds: number } } | { failure: string };

/**
 * Đăng nhập bằng email và mật khẩu.
 *
 * @param identifier - Email của nhân viên.
 * @param password - Mật khẩu.
 * @returns Kết quả đăng nhập; không ném, mất mạng thì trả câu hệ thống tạm thời gián đoạn.
 */
export const signIn = async (identifier: string, password: string): Promise<SignInResult> => {
  try {
    const res = await postLogin(identifier, password);
    if (res.ok) return { ok: true };
    const problem = (await res.json().catch(() => ({}))) as { code?: string };
    if (res.status === 429 && problem.code === TOO_MANY_ATTEMPTS) {
      return { lockout: { text: errorText(problem, res), seconds: waitSeconds(res) } };
    }
    return {
      failure: res.status === 401 && problem.code === INVALID_CREDENTIALS ? messages.auth.invalidCredentials : messages.auth.unavailable,
    };
  } catch {
    return { failure: messages.auth.unavailable };
  }
};
