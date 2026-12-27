import { api } from "@/shared/api/client";
import type { Assignment } from "../model/assignments";

/**
 * Tạo nhân viên mới. Không có `assignments` khi người dùng không được giao vai trò.
 *
 * @param body - Tên hiển thị, email và các phân công.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const createStaff = (body: { displayName: string; email: string; assignments?: Assignment[] }) =>
  api().POST("/api/staff", { body });
