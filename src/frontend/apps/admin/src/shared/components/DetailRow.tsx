import type { ReactNode } from "react";

/**
 * Một dòng thông tin: tên ở trên, giá trị ở dưới hoặc bên phải; giá trị dài được ngắt dòng.
 *
 * @param props - `term` là tên dòng, `children` là giá trị.
 * @returns Cặp `dt` và `dd`, đặt trong một `dl`.
 */
export const DetailRow = ({ term, children }: { term: string; children: ReactNode }) => (
  <div className="grid gap-1 sm:grid-cols-[11rem_1fr] sm:items-center">
    <dt className="text-sm text-muted">{term}</dt>
    <dd className="text-sm font-medium break-words">{children}</dd>
  </div>
);
