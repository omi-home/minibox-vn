import { api } from "@/shared/api/client";

/**
 * Mở khóa tài khoản một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const unlockStaff = (id: string) => api().POST("/api/staff/{id}/unlock", { params: { path: { id } } });
