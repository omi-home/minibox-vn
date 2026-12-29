import { api } from "@/shared/api/client";
import type { Assignment } from "../model/assignments";

/**
 * Thay toàn bộ phân công của một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @param body - `version` đã đọc và các phân công mới.
 * @param key - Khóa chống trùng do form giữ, gửi lại khi mất mạng.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const changeAssignments = (id: string, body: { version: number; assignments: Assignment[] }, key: string) =>
  api().PUT("/api/staff/{id}/assignments", { params: { path: { id } }, body, headers: { "Idempotency-Key": key } });
