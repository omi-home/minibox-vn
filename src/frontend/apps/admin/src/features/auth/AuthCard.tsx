"use client";
import { LockKeyIcon, PrinterIcon, ReceiptIcon, WarehouseIcon } from "@phosphor-icons/react";
import { Box, BrandScene, Logo, type ThemeMode, ThemeToggle } from "@minibox/ui";
import { type ReactNode, useState } from "react";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE } from "@/shared/model/theme";
import { BrandArt, OrbitStage } from "./BrandArt";

const highlights = [
  { icon: ReceiptIcon, text: messages.auth.orders },
  { icon: PrinterIcon, text: messages.auth.production },
  { icon: WarehouseIcon, text: messages.auth.warehouse },
];

/**
 * Khung màn hình xác thực: panel thương hiệu với hệ hộp quay bên trái (từ 1024px); bên phải là cảnh nền, form đặt trên thẻ bề mặt.
 *
 * @param props - `title` là h1, `description` là câu dẫn, `theme` là chế độ giao diện ban đầu (nút đổi giao diện ghi cookie), `children` là form.
 * @returns Trang xác thực.
 */
export const AuthCard = ({ title, description, theme: initialTheme, children }: { title: string; description: string; theme: ThemeMode; children: ReactNode }) => {
  const [theme, setTheme] = useState(initialTheme);
  const changeTheme = (mode: ThemeMode) => {
    setTheme(mode);
    document.cookie = `${THEME_COOKIE}=${mode}; Path=/; Max-Age=31536000; SameSite=Lax`;
    if (mode === "system") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = mode;
  };
  return (
    <div className="grid min-h-dvh lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
      <BrandScene />
      <aside className="relative hidden overflow-hidden px-12 py-10 text-brand-foreground lg:flex lg:flex-col lg:gap-6 xl:px-16">
        <BrandArt />
        <div className="relative">
          <Logo tone="inverse" className="text-2xl" />
        </div>
        <OrbitStage />
        <div className="relative max-w-md space-y-6">
          <div className="space-y-3">
            <p className="text-xs font-semibold tracking-widest text-brand-muted uppercase">{messages.auth.eyebrow}</p>
            <p className="text-4xl leading-tight font-bold tracking-tight text-balance">{messages.auth.brandTitle}</p>
            <p className="text-sm text-brand-muted">{messages.auth.lead}</p>
          </div>
          <ul className="space-y-3 text-sm">
            {highlights.map(({ icon: Icon, text }) => (
              <li key={text} className="flex items-center gap-3">
                <span className="grid size-8 shrink-0 place-items-center rounded-box bg-brand-foreground/12">
                  <Icon aria-hidden className="size-4.5" />
                </span>
                {text}
              </li>
            ))}
          </ul>
          <p className="flex items-center gap-2 border-t border-brand-border pt-5 text-xs text-brand-muted">
            <LockKeyIcon aria-hidden className="size-4 shrink-0" />
            {messages.auth.notice}
          </p>
        </div>
      </aside>
      <main className="relative flex flex-col items-center justify-center px-4 pt-20 pb-10 sm:px-8">
        <div className="absolute top-4 right-4 flex items-center rounded-lg border border-border bg-surface p-1 shadow-box-1 sm:top-6 sm:right-6">
          <ThemeToggle plain className="flex" value={theme} onChange={changeTheme} />
        </div>
        <Box depth={2} className="w-full max-w-md space-y-8 p-6 sm:p-8">
          <div className="lg:hidden">
            <Logo className="text-2xl" />
          </div>
          <header className="space-y-1.5">
            <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
            <p className="text-sm text-muted">{description}</p>
          </header>
          {children}
          <p className="border-t border-border pt-5 text-center text-xs text-muted">{messages.auth.footer(new Date().getFullYear())}</p>
        </Box>
      </main>
    </div>
  );
};
