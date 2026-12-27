"use client";
import { HouseIcon, SignOutIcon, UserCircleIcon } from "@phosphor-icons/react";
import { AdminShell, type ThemeMode, toast } from "@minibox/ui";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { type ReactNode, useState } from "react";
import { PageLeafContext } from "./PageLeaf";
import { sectionsFor } from "./Sections";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE } from "@/shared/model/theme";

/**
 * Khung trang admin: menu chỉ có mục người dùng được vào, đánh dấu mục của trang hiện tại (kể cả trang con);
 * trang chi tiết (báo tên qua `PageLeaf`) có đường dẫn Trang chủ, mục cha, tên trang;
 * menu tài khoản có tên, email, hồ sơ và đăng xuất; nút đổi giao diện ghi cookie.
 *
 * @param props - `displayName`, `email` và `permissions` của người đăng nhập, `theme` là chế độ giao diện ban đầu, `children` là nội dung trang.
 * @returns Khung trang admin.
 */
export const Shell = ({
  displayName,
  email,
  permissions,
  theme: initialTheme,
  children,
}: {
  displayName: string;
  email: string;
  permissions: string[];
  theme: ThemeMode;
  children: ReactNode;
}) => {
  const router = useRouter();
  const pathname = usePathname();
  const [pageLeaf, setPageLeaf] = useState<string>();
  // Hồ sơ không nằm trong menu điều hướng nên khung không tự suy được tiêu đề và đường dẫn.
  const leaf = pathname === "/me" ? messages.shell.profile : pageLeaf;
  const sections = sectionsFor(permissions).map((section) => ({
    ...section,
    current: pathname === section.href || pathname.startsWith(`${section.href}/`),
  }));
  const parent = sections.find((section) => section.current);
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
      nav={[
        { href: "/", label: messages.shell.home, icon: <HouseIcon />, current: pathname === "/" },
        ...sections.map(({ href, label, icon, current }) => ({ href, label, icon, current, group: messages.shell.adminGroup })),
      ]}
      title={leaf}
      breadcrumb={
        leaf
          ? [{ label: messages.shell.home, href: "/" }, ...(parent ? [{ label: parent.label, href: parent.href }] : []), { label: leaf }]
          : undefined
      }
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
      user={{
        name: displayName,
        detail: email,
        menu: [
          { label: messages.shell.profile, icon: <UserCircleIcon />, onSelect: () => router.push("/me") },
          { label: messages.shell.signOut, icon: <SignOutIcon />, tone: "danger", onSelect: signOut },
        ],
      }}
    >
      <PageLeafContext.Provider value={setPageLeaf}>{children}</PageLeafContext.Provider>
    </AdminShell>
  );
};
