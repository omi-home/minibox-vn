import { Box } from "@minibox/ui";
import type { ReactNode } from "react";

/**
 * Khung có tiêu đề cho một nhóm nội dung. Có `action` thì nút hiện cùng hàng với tiêu đề; không có thì chỉ có tiêu đề.
 *
 * @param props - `title` là tiêu đề thẻ, `action` là nút ở đầu thẻ (không bắt buộc), `children` là nội dung thẻ.
 * @returns Khối `section` có tiêu đề.
 */
export const Card = ({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) => (
  <Box asChild className="space-y-4">
    <section>
      {action ? (
        <div className="flex items-center justify-between gap-4">
          <h2 className="font-display text-base font-semibold">{title}</h2>
          {action}
        </div>
      ) : (
        <h2 className="font-display text-base font-semibold">{title}</h2>
      )}
      {children}
    </section>
  </Box>
);
