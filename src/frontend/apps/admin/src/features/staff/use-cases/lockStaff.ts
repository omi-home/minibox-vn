import { api } from "@/shared/api/client";

/**
 * Khóa tài khoản một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const lockStaff = (id: string) => api().POST("/api/staff/{id}/lock", { params: { path: { id } } });
