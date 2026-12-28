import { problemCode } from "@minibox/api-clients";
import { api } from "@/shared/api/client";
import { errorText } from "@/shared/model/errorText";
import { messages } from "@/shared/model/messages";

/** Kết quả bắt đầu bật hai lớp: khóa cần quét, tài khoản đã bật từ trước, hoặc câu lỗi để hiện. */
export type StartMfaSetupResult =
  | { enrollment: { secret: string; otpauthUri: string } }
  | { alreadyEnabled: true }
  | { failure: string };

/**
 * Xin khóa để bật xác thực hai lớp.
 *
 * @returns Kết quả bắt đầu; không ném, mất mạng thì trả câu hệ thống tạm thời gián đoạn.
 */
export const startMfaSetup = async (): Promise<StartMfaSetupResult> => {
  try {
    const { data, error, response } = await api().POST("/api/auth/mfa/enroll");
    if (data) return { enrollment: data };
    if (problemCode(error) === "mfa_already_enabled") return { alreadyEnabled: true };
    return { failure: errorText(error, response) };
  } catch {
    return { failure: messages.auth.unavailable };
  }
};
