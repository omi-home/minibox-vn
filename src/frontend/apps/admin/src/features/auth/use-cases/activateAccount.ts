import { messages } from "@/shared/model/messages";
import { postActivate } from "../api/authApi";

/** Mã lỗi của BFF khi link kích hoạt hỏng, đã dùng hoặc hết hạn. */
const LINK_INVALID = "activation_link_invalid";

/** Mã lỗi mật khẩu của BFF và câu hiện dưới ô `Mật khẩu mới`. */
const passwordErrors: Record<string, string> = {
  password_too_short: messages.auth.passwordTooShort,
  password_too_long: messages.auth.passwordTooLong,
  password_too_common: messages.auth.passwordTooCommon,
};

/** Kết quả kích hoạt: thành công, link hết hiệu lực, hoặc câu lỗi kèm chỗ hiện. */
export type ActivateResult = { ok: true } | { invalidLink: true } | { field: "password" | "form"; text: string };

/**
 * Đặt mật khẩu lần đầu cho tài khoản.
 *
 * @param token - Token trong link kích hoạt.
 * @param password - Mật khẩu mới.
 * @returns Kết quả kích hoạt; không ném, mất mạng thì trả câu hệ thống tạm thời gián đoạn.
 */
export const activateAccount = async (token: string, password: string): Promise<ActivateResult> => {
  try {
    const res = await postActivate(token, password);
    if (res.ok) return { ok: true };
    const { code = "" } = (await res.json().catch(() => ({}))) as { code?: string };
    if (code === LINK_INVALID) return { invalidLink: true };
    return passwordErrors[code] ? { field: "password", text: passwordErrors[code] } : { field: "form", text: messages.auth.unavailable };
  } catch {
    return { field: "form", text: messages.auth.unavailable };
  }
};
