import { bff } from "@/shared/api/bff";
import { dataOf } from "@/shared/model/dataOf";

/**
 * Đọc danh sách nhân viên ở server.
 *
 * @returns Các nhân viên.
 * @throws Error khi BFF lỗi.
 */
export const listStaff = async () => dataOf(await (await bff()).GET("/api/staff")).items;
