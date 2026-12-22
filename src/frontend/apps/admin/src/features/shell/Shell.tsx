"use client";
import { HouseIcon, SignOutIcon } from "@phosphor-icons/react";
import { AdminShell, type ThemeMode, toast } from "@minibox/ui";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { type ReactNode, useState } from "react";
import { messages } from "@/shared/messages";
import { THEME_COOKIE } from "@/shared/theme";

/**
 * Khung trang admin: menu tài khoản có tên, email và mục đăng xuất; nút đổi giao diện ghi cookie.
 *
 * @param props - `displayName` và `email` của người đăng nhập, `theme` là chế độ giao diện ban đầu, `children` là nội dung trang.
 * @returns Khung trang admin.
 */
export const Shell = ({ displayName, email, theme: initialTheme, children }: { displayName: string; email: string; theme: ThemeMode; children: ReactNode }) => {
  const router = useRouter();
  const [theme, setTheme] = useState(initialTheme);
  const signOut = async () => {
    const res = await fetch("/api/auth/logout", { method: "POST" }).catch(() => undefined);
    if (!res?.ok) {
      toast({ tone: "danger", title: messages.shell.signOutFailedTitle, description: messages.shell.signOutFailedDescription });
      return;
    }
    router.replace("/login");
    router.refresh();
  };
  return (
    <AdminShell
      nav={[{ href: "/", label: messages.shell.home, icon: <HouseIcon />, current: true }]}
      link={Link}
      onNavigate={(href) => router.push(href)}
      theme={{
        value: theme,
        onChange: (mode) => {
          setTheme(mode);
          document.cookie = `${THEME_COOKIE}=${mode}; Path=/; Max-Age=31536000; SameSite=Lax`;
          if (mode === "system") delete document.documentElement.dataset.theme;
          else document.documentElement.dataset.theme = mode;
        },
      }}
      user={{ name: displayName, detail: email, menu: [{ label: messages.shell.signOut, icon: <SignOutIcon />, tone: "danger", onSelect: signOut }] }}
    >
      {children}
    </AdminShell>
  );
};
