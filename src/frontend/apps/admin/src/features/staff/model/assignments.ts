import { messages } from "@/shared/model/messages";

/** Một phân công vai trò kèm phạm vi, như API nhận và trả; hai danh sách rỗng là toàn hệ thống. */
export type Assignment = { roleCode: string; farms: string[]; warehouses: string[] };

/** Một phân công đang sửa; `farms` và `warehouses` là chữ người dùng gõ. */
export type Draft = { role: string; limited: boolean; farms: string; warehouses: string };

/** Mã của vai trò Chủ shop, luôn có phạm vi toàn hệ thống. */
export const ownerRole = "owner";

// Cùng mẫu mã và giới hạn với `ValidateAssignments` của identity.
const scopeCode = /^[a-z0-9][a-z0-9-]{0,39}$/;
const maxScopeCodes = 50;

const codes = (text: string) => [...new Set(text.split(/[,\s]+/).filter(Boolean))];

/**
 * Đổi phân công đã lưu sang dạng đang sửa.
 *
 * @param assignments - Các phân công của nhân viên.
 * @returns Một draft cho mỗi phân công.
 */
export const toDrafts = (assignments: Assignment[]): Draft[] =>
  assignments.map((a) => ({
    role: a.roleCode,
    limited: a.farms.length + a.warehouses.length > 0,
    farms: a.farms.join(", "),
    warehouses: a.warehouses.join(", "),
  }));

/**
 * Đổi draft sang dữ liệu gửi đi: tách mã, bỏ mã lặp; không giới hạn hoặc là Chủ shop thì phạm vi rỗng.
 *
 * @param drafts - Các phân công đang sửa.
 * @returns Một phân công cho mỗi draft.
 */
export const fromDrafts = (drafts: Draft[]): Assignment[] =>
  drafts.map((d) => {
    const limited = d.limited && d.role !== ownerRole;
    return { roleCode: d.role, farms: limited ? codes(d.farms) : [], warehouses: limited ? codes(d.warehouses) : [] };
  });

/**
 * Kiểm tra các phân công đang sửa. Giới hạn số trang trại và kho tính trên mọi vai trò, báo ở phân công làm vượt.
 *
 * @param drafts - Các phân công đang sửa.
 * @returns Câu lỗi của từng draft theo đúng thứ tự, chuỗi rỗng là hợp lệ.
 */
export const draftErrors = (drafts: Draft[]): string[] => {
  const text = messages.assignment.errors;
  const scopes = new Set<string>();
  let over = false;
  return fromDrafts(drafts).map(({ roleCode, farms, warehouses }, i) => {
    for (const code of farms) scopes.add(`farm:${code}`);
    for (const code of warehouses) scopes.add(`wh:${code}`);
    const crossed = !over && scopes.size > maxScopeCodes;
    over ||= crossed;
    const all = [...farms, ...warehouses];
    if (!roleCode) return text.role;
    if (drafts.findIndex((d) => d.role === roleCode) !== i) return text.duplicate;
    if (drafts[i]?.limited && roleCode !== ownerRole && !all.length) return text.scope;
    if (!all.every((code) => scopeCode.test(code))) return text.format;
    return crossed ? text.tooMany : "";
  });
};
