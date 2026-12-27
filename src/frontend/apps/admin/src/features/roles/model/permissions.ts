import { messages } from "@/shared/model/messages";

/** Một quyền trong danh mục: mã, nhãn, gợi ý và có phải thao tác nhạy cảm (phải xác thực lại) không. */
export type PermissionItem = {
  /** Mã quyền, ví dụ `identity.staff.read`. */
  code: string;
  /** Tên hiển thị của quyền. */
  label: string;
  /** Câu giải thích quyền làm được gì. */
  hint: string;
  /** `true` khi thao tác bằng quyền này phải xác thực lại. */
  sensitive: boolean;
};

/** Một nhóm quyền trong danh mục. */
export type PermissionGroup = {
  /** Tên nhóm. */
  group: string;
  /** Các quyền của nhóm, theo thứ tự hiện. */
  items: PermissionItem[];
};

const text = messages.permissionCatalogue;

/**
 * Danh mục quyền của trang vai trò. Chỉ gồm quyền đã có API dùng ở L2; lát sau thêm quyền nào thì khai thêm ở đây.
 */
export const permissionGroups: PermissionGroup[] = [
  {
    group: text.groups.staff,
    items: [
      { code: "identity.staff.read", ...text.items["identity.staff.read"], sensitive: false },
      { code: "identity.staff.manage", ...text.items["identity.staff.manage"], sensitive: true },
      { code: "identity.assignment.manage", ...text.items["identity.assignment.manage"], sensitive: true },
    ],
  },
  {
    group: text.groups.role,
    items: [
      { code: "identity.role.read", ...text.items["identity.role.read"], sensitive: false },
      { code: "identity.role.manage", ...text.items["identity.role.manage"], sensitive: true },
    ],
  },
  {
    group: text.groups.audit,
    items: [{ code: "identity.audit.read", ...text.items["identity.audit.read"], sensitive: false }],
  },
];
