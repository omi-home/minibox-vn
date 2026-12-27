"use client";
import { createContext, useContext, useLayoutEffect } from "react";

/** Nơi `Shell` nhận tên trang chi tiết; `undefined` là không còn trang nào báo tên. Ngoài `Shell` thì bỏ qua. */
export const PageLeafContext = createContext<(label: string | undefined) => void>(() => {});

/**
 * Báo cho `Shell` mục cuối của đường dẫn khi trang chi tiết đang mở, xóa khi rời trang. Không vẽ gì.
 *
 * @param props - `label` là tên mục cuối.
 * @returns `null`.
 */
export const PageLeaf = ({ label }: { label: string }) => {
  const report = useContext(PageLeafContext);
  useLayoutEffect(() => {
    report(label);
    return () => report(undefined);
  }, [label, report]);
  return null;
};
