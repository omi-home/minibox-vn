import { api } from "@/shared/api/client";

/**
 * Đổi mật khẩu của chính người dùng.
 *
 * @param body - Mật khẩu hiện tại và mật khẩu mới.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const changePassword = (body: { currentPassword: string; newPassword: string }) =>
  api().POST("/api/me/password", { body });
