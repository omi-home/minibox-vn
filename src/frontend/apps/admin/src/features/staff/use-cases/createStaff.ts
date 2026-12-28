import { api } from "@/shared/api/client";
import type { Assignment } from "../model/assignments";

/**
 * Tạo nhân viên mới. Không có `assignments` khi người dùng không được giao vai trò.
 *
 * @param body - Tên hiển thị, email và các phân công.
 * @param key - Khóa chống trùng do form giữ, gửi lại khi mất mạng.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const createStaff = (body: { displayName: string; email: string; assignments?: Assignment[] }, key: string) =>
  api().POST("/api/staff", { body, headers: { "Idempotency-Key": key } });
