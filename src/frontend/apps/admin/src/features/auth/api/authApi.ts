/**
 * Gửi JSON tới một route xác thực của BFF.
 *
 * @param url - Đường dẫn route.
 * @param body - Thân request.
 * @returns Response thô; lỗi mạng thì ném.
 */
const postJson = (url: string, body: object): Promise<Response> =>
  fetch(url, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

/**
 * Gọi đăng nhập bằng email và mật khẩu.
 *
 * @param identifier - Email của nhân viên.
 * @param password - Mật khẩu.
 * @returns Response thô; lỗi mạng thì ném.
 */
export const postLogin = (identifier: string, password: string): Promise<Response> =>
  postJson("/api/auth/login", { identifier, password });

/**
 * Gọi đặt mật khẩu lần đầu bằng token kích hoạt.
 *
 * @param token - Token trong link kích hoạt.
 * @param password - Mật khẩu mới.
 * @returns Response thô; lỗi mạng thì ném.
 */
export const postActivate = (token: string, password: string): Promise<Response> =>
  postJson("/api/auth/activate", { token, password });
