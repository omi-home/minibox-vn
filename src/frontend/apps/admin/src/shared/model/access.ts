import type { SessionUser } from "./session";

/**
 * Người dùng có quyền này ở toàn hệ thống không. Chỉ để ẩn/hiện giao diện; service vẫn tự kiểm quyền.
 *
 * @param user - Người dùng của phiên.
 * @param permission - Mã quyền, ví dụ `identity.staff.read`.
 * @returns `true` khi có quyền.
 */
export const can = (user: SessionUser, permission: string): boolean => user.permissions.includes(permission);
