import { postLogout } from "../api/shellApi";

/**
 * Đăng xuất phiên hiện tại.
 *
 * @returns `true` khi BFF trả thành công; `false` khi BFF lỗi hoặc mất mạng.
 */
export const signOut = async (): Promise<boolean> => {
  try {
    const res = await postLogout();
    return res.ok;
  } catch {
    return false;
  }
};
