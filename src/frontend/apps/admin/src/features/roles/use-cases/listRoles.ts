import { bff } from "@/shared/api/bff";
import { dataOf } from "@/shared/model/dataOf";

/**
 * Đọc danh sách vai trò ở server.
 *
 * @returns Các vai trò.
 * @throws Error khi BFF lỗi.
 */
export const listRoles = async () => dataOf(await (await bff()).GET("/api/roles")).items;
