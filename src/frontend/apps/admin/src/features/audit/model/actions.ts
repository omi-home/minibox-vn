import { messages } from "@/shared/model/messages";

const actions: Record<string, string> = messages.audit.actions;
const values: Record<string, string> = { ...messages.audit.permissions, ...messages.staff.status };

/**
 * Nhãn tiếng Việt của một mã thao tác trong nhật ký.
 *
 * @param action - Mã thao tác, ví dụ `staff_locked`.
 * @returns Nhãn, hoặc chính mã khi chưa có nhãn.
 */
export const actionLabel = (action: string): string => actions[action] ?? action;

/**
 * Nhãn của một giá trị trước hoặc sau khi đổi trong nhật ký.
 *
 * @param value - Mã quyền, trạng thái tài khoản hoặc chuỗi đã đọc được.
 * @returns Nhãn của mã quyền hay trạng thái, chuỗi khác giữ nguyên.
 */
export const valueLabel = (value: string): string => values[value] ?? value;
