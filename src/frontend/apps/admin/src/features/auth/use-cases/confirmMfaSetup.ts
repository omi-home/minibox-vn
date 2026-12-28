import { problemCode } from "@minibox/api-clients";
import { api } from "@/shared/api/client";
import { errorText } from "@/shared/model/errorText";

/** Kết quả xác nhận bật hai lớp: mã khôi phục, hoặc câu lỗi kèm việc tài khoản đã bật từ trước hay chưa. */
export type ConfirmMfaSetupResult = { codes: string[] } | { alreadyEnabled: boolean; failure: string };

/**
 * Xác nhận bật xác thực hai lớp bằng mã đầu tiên của ứng dụng xác thực.
 *
 * @param code - Mã 6 số.
 * @returns Kết quả xác nhận; mất mạng thì ném.
 */
export const confirmMfaSetup = async (code: string): Promise<ConfirmMfaSetupResult> => {
  const { data, error, response } = await api().POST("/api/auth/mfa/confirm", { body: { code } });
  if (data) return { codes: data.recoveryCodes };
  return { alreadyEnabled: problemCode(error) === "mfa_already_enabled", failure: errorText(error, response) };
};
