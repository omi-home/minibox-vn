/**
 * Gọi đăng xuất của BFF, xóa cookie phiên.
 *
 * @returns Response thô; lỗi mạng thì ném.
 */
export const postLogout = (): Promise<Response> => fetch("/api/auth/logout", { method: "POST" });
