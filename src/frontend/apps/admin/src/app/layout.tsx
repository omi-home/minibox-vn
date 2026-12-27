import { Toaster } from "@minibox/ui";
import { fontVariables } from "@minibox/ui/fonts";
import type { Metadata, Viewport } from "next";
import { cookies } from "next/headers";
import { connection } from "next/server";
import type { ReactNode } from "react";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";
import "./globals.css";

/** Viewport phủ cả tai thỏ/thanh home để component dùng env(safe-area-inset-*). */
export const viewport: Viewport = { width: "device-width", initialScale: 1, viewportFit: "cover" };

/** Metadata mặc định của app quản trị; chặn bot index. */
export const metadata: Metadata = { title: messages.appTitle, robots: { index: false, follow: false } };

/**
 * Layout gốc của app admin: khung HTML bao mọi trang, gắn biến font tự host và chế độ giao diện từ cookie.
 *
 * @param props - `children` là nội dung trang hiện tại.
 * @returns Khung HTML của trang.
 * @remarks Mọi trang render động để Next gắn nonce CSP của request (proxy.ts) vào script.
 */
const RootLayout = async ({ children }: { children: ReactNode }) => {
  await connection();
  const theme = themeOf((await cookies()).get(THEME_COOKIE)?.value);
  return (
    <html lang="vi" className={fontVariables} data-theme={theme === "system" ? undefined : theme} suppressHydrationWarning>
      <body>
        {children}
        <Toaster />
      </body>
    </html>
  );
};

export default RootLayout;
