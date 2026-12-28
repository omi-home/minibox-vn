import { messages } from "./messages";

/**
 * Chuỗi phạm vi của một phân công: mã farm rồi mã kho, nối bằng dấu phẩy.
 *
 * @param scope - Mã farm và mã kho được giao.
 * @returns Chuỗi mã, hoặc câu toàn hệ thống khi cả hai danh sách rỗng.
 */
export const scopeText = (scope: { farms: string[]; warehouses: string[] }): string =>
  [...scope.farms, ...scope.warehouses].join(", ") || messages.assignment.scopeAll;
