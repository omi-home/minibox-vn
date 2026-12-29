import { api } from "@/shared/api/client";

/**
 * Mở khóa tài khoản một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @param key - Khóa chống trùng do form giữ, gửi lại khi mất mạng.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const unlockStaff = (id: string, key: string) =>
  api().POST("/api/staff/{id}/unlock", { params: { path: { id } }, headers: { "Idempotency-Key": key } });
