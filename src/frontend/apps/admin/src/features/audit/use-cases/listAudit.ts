import { bff } from "@/shared/api/bff";
import { dataOf } from "@/shared/model/dataOf";

/**
 * Đọc một trang nhật ký ở server.
 *
 * @param query - Bộ lọc; bỏ trống thì không lọc theo mục đó.
 * @returns Trang nhật ký.
 * @throws Error khi BFF lỗi.
 */
export const listAudit = async (query: { page?: number; action?: string; actorId?: string; from?: string; to?: string; subjectId?: string }) =>
  dataOf(await (await bff()).GET("/api/audit", { params: { query } }));
