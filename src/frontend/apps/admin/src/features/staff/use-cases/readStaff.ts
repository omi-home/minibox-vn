import { bff } from "@/shared/api/bff";
import { dataOf } from "@/shared/model/dataOf";

/**
 * Đọc một nhân viên ở server.
 *
 * @param id - `id` trên URL.
 * @returns Nhân viên, hoặc `undefined` khi không có nhân viên đó.
 * @throws Error khi BFF lỗi.
 */
export const readStaff = async (id: string) => {
  const result = await (await bff()).GET("/api/staff/{id}", { params: { path: { id } } });
  // 400: id trong URL không phải UUID, bị bộ kiểm hợp đồng chặn.
  if (result.response.status === 404 || result.response.status === 400) return undefined;
  return dataOf(result);
};
