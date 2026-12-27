import { api } from "@/shared/api/client";

/**
 * Thay toàn bộ tập quyền của một vai trò.
 *
 * @param code - Mã vai trò trên URL.
 * @param body - Version vai trò đã đọc và tập quyền mới.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const changeRolePermissions = (code: string, body: { version: number; permissions: string[] }) =>
  api().PUT("/api/roles/{code}/permissions", { params: { path: { code } }, body });
