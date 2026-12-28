import { api } from "@/shared/api/client";
import type { Assignment } from "../model/assignments";

/**
 * Thay toàn bộ phân công của một nhân viên.
 *
 * @param id - `id` nhân viên trên URL.
 * @param body - `version` đã đọc và các phân công mới.
 * @returns Nguyên kết quả của `api()`; mất mạng thì ném.
 */
export const changeAssignments = (id: string, body: { version: number; assignments: Assignment[] }) =>
  api().PUT("/api/staff/{id}/assignments", { params: { path: { id } }, body });
