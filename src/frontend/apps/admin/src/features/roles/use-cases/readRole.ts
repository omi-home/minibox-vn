import { bff } from "@/shared/api/bff";
import { dataOf } from "@/shared/model/dataOf";

/**
 * Đọc một vai trò ở server.
 *
 * @param code - Mã vai trò trên URL.
 * @returns Vai trò, hoặc `undefined` khi không có vai trò đó.
 * @throws Error khi BFF lỗi.
 */
export const readRole = async (code: string) => {
  const result = await (await bff()).GET("/api/roles/{code}", { params: { path: { code } } });
  // 400: mã trong URL sai mẫu, bị bộ kiểm hợp đồng chặn.
  if (result.response.status === 404 || result.response.status === 400) return undefined;
  return dataOf(result);
};
