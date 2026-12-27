import type { ReactNode } from "react";

/** Một mục quản trị: hiện ở menu và ở thẻ trên trang chủ. */
export type Section = {
  /** Đường dẫn của trang chính; trang con nằm dưới đường dẫn này. */
  href: string;
  /** Tên mục. */
  label: string;
  /** Câu mô tả trên thẻ ở trang chủ. */
  description: string;
  /** Mã quyền cần có để thấy mục. */
  permission: string;
  /** Biểu tượng (trang trí); lấy từ `@phosphor-icons/react/ssr` để dùng được ở Server Component. */
  icon: ReactNode;
};

/** Mọi mục quản trị đã có trang, theo thứ tự hiện. Chỉ khai mục khi trang của nó đã có. */
export const sections: Section[] = [];

/**
 * Các mục người dùng được vào.
 *
 * @param permissions - Mã quyền của người dùng.
 * @returns Mục có quyền nằm trong `permissions`, giữ thứ tự của {@link sections}.
 */
export const sectionsFor = (permissions: string[]): Section[] => sections.filter((s) => permissions.includes(s.permission));
