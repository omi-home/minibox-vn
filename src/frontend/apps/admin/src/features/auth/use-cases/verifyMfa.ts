import { api } from "@/shared/api/client";
import { errorText } from "@/shared/model/errorText";

/**
 * Xác minh mã hai lớp (mã 6 số hoặc mã khôi phục) cho phiên hiện tại.
 *
 * @param code - Mã đã bỏ khoảng trắng.
 * @returns Câu lỗi để hiện, `undefined` khi mã đạt; mất mạng thì ném.
 */
export const verifyMfa = async (code: string): Promise<string | undefined> => {
  const { error, response } = await api().POST("/api/auth/mfa/verify", { body: { code } });
  return response.ok ? undefined : errorText(error, response);
};
