import { api } from "@/shared/api/client";

/**
 * Cấp lại link kích hoạt cho một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const reissueActivationLink = (id: string) =>
  api().POST("/api/staff/{id}/activation-link", { params: { path: { id } } });
