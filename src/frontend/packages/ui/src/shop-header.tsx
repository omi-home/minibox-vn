"use client";
/*
 * Phần tương tác của thanh đầu shop (BRD §5.2): ô tìm kiếm (nằm trên thanh từ laptop, nút mở hộp tìm dưới laptop) và menu tài
 * khoản dạng avatar (liên kết tài khoản + lựa chọn giao diện, ngôn ngữ, tiền tệ cho mọi cỡ màn hình).
 */
import { MagnifyingGlassIcon, UserIcon, XIcon } from "@phosphor-icons/react";
import { Dialog, DropdownMenu as RMenu } from "radix-ui";
import { type ElementType, type ReactNode, useState } from "react";
import { initials, type PreferenceChoice, RadioSection } from "./admin-shell";
import { overlay } from "./components";
import { surface } from "./field";
import { cx } from "./cx";

const iconButton =
  "relative flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-box text-muted transition-[color,background-color,transform] hover:bg-surface-sunken hover:text-foreground active:scale-95 lg:size-10 [&_svg]:size-5";

/** Thuộc tính của {@link HeaderSearch}. */
export type HeaderSearchProps = {
  /** Trang kết quả nhận `GET ?q=` (theo locale). */
  action: string;
  /** Nhãn ô tìm, nút mở và tiêu đề hộp tìm. */
  label: string;
  /** Gợi ý trong ô (vd. "Tìm đèn, chậu, figure"). */
  placeholder: string;
  /** Nhãn nút đóng hộp tìm. */
  closeLabel: string;
  /** Từ khoá đang tìm (trang kết quả điền lại). */
  defaultValue?: string;
};

/** Form tìm: ô bo tròn hẳn (phân biệt ô nhập trong form, design-system §3) có kính lúp bên trái. */
const SearchForm = ({ action, label, placeholder, defaultValue, autoFocus }: Omit<HeaderSearchProps, "closeLabel"> & { autoFocus?: boolean }) => (
  <form role="search" action={action} className="relative w-full">
    <MagnifyingGlassIcon aria-hidden className="pointer-events-none absolute top-1/2 left-3.5 size-5 -translate-y-1/2 text-muted" />
    <input
      type="search"
      name="q"
      required
      aria-label={label}
      placeholder={placeholder}
      defaultValue={defaultValue}
      autoFocus={autoFocus}
      enterKeyHint="search"
      className={cx(surface, "h-11 rounded-full! pl-10! lg:h-10")}
    />
  </form>
);

/**
 * Tìm kiếm trên thanh đầu shop: từ laptop là ô tìm ngay trên thanh; dưới laptop là nút kính lúp mở hộp tìm trượt từ đỉnh màn hình
 * (chừa safe area). Gửi form là `GET action?q=`.
 *
 * @param props - {@link HeaderSearchProps}.
 * @returns Ô tìm (laptop trở lên) và nút + hộp tìm (dưới laptop).
 */
export const HeaderSearch = ({ closeLabel, ...form }: HeaderSearchProps) => {
  const [open, setOpen] = useState(false);
  return (
    <>
      <div className="hidden min-w-0 flex-1 lg:block">
        <SearchForm {...form} />
      </div>
      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Trigger aria-label={form.label} title={form.label} className={cx(iconButton, "lg:hidden")}>
          <MagnifyingGlassIcon aria-hidden />
        </Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Overlay className={overlay} />
          <Dialog.Content
            aria-describedby={undefined}
            className="chamfer fixed inset-x-0 top-0 z-modal flex origin-top items-center gap-2 rounded-b-lg border border-border bg-surface-raised px-3 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3 shadow-box-3 outline-none data-[state=open]:animate-lid-open sm:inset-x-auto sm:top-[12dvh] sm:left-1/2 sm:w-[36rem] sm:-translate-x-1/2 sm:rounded-lg sm:pt-3"
          >
            <Dialog.Title className="sr-only">{form.label}</Dialog.Title>
            <SearchForm {...form} autoFocus />
            <Dialog.Close aria-label={closeLabel} className={iconButton}>
              <XIcon aria-hidden />
            </Dialog.Close>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
};

/** Một mục liên kết hoặc thao tác của {@link AccountMenu}. */
export type AccountMenuItem = {
  /** Nhãn. */
  label: string;
  /** Trang mở khi chọn; vắng thì gọi `onSelect`. */
  href?: string;
  /** Thao tác khi chọn (vd. đăng xuất). */
  onSelect?: () => void;
  /** Icon trước nhãn (trang trí). */
  icon?: ReactNode;
  /** `danger` cho thao tác thoát/phá huỷ: tách xuống cuối, chữ đỏ. */
  tone?: "danger";
};

/** Thuộc tính của {@link AccountMenu}. */
export type AccountMenuProps = {
  /** Nhãn đọc của nút avatar (vd. "Tài khoản", "Tài khoản, đã đăng nhập"). */
  label: string;
  /** Tên khách đã đăng nhập (chữ cái đầu làm avatar); vắng thì avatar là icon người. */
  name?: string;
  /** Dòng đầu trong menu (vd. lời chào hoặc tên). */
  heading?: string;
  /** Liên kết, thao tác của tài khoản. */
  items: AccountMenuItem[];
  /** Nhóm lựa chọn hiển thị (giao diện, ngôn ngữ, tiền tệ). */
  preferences?: { label: string; choice: PreferenceChoice<{ value: string; label: string; hint?: string; icon?: ReactNode }> }[];
  /** Component link (vd. `next/link`); mặc định `<a>`. */
  link?: ElementType;
};

const menuItem =
  "flex h-11 cursor-pointer items-center gap-2.5 rounded-box px-3 text-sm outline-none select-none data-highlighted:bg-surface-sunken lg:h-10 [&_svg]:size-4";

/**
 * Menu tài khoản trên thanh đầu shop: nút avatar tròn (chữ cái đầu khi đã đăng nhập, icon người khi chưa) mở menu gồm liên kết
 * tài khoản và các nhóm lựa chọn hiển thị. Có ở mọi cỡ màn hình nên dưới laptop đây là chỗ đổi giao diện, ngôn ngữ, tiền tệ.
 *
 * @param props - {@link AccountMenuProps}.
 * @returns Nút avatar và menu.
 */
export const AccountMenu = ({ label, name, heading, items, preferences = [], link: Link = "a" }: AccountMenuProps) => {
  const normal = items.filter((item) => item.tone !== "danger");
  const danger = items.filter((item) => item.tone === "danger");
  const entry = (item: AccountMenuItem) => {
    const content = (
      <>
        {item.icon && <span aria-hidden>{item.icon}</span>}
        {item.label}
      </>
    );
    return item.href ? (
      <RMenu.Item key={item.label} asChild className={menuItem}>
        <Link href={item.href}>{content}</Link>
      </RMenu.Item>
    ) : (
      <RMenu.Item key={item.label} onSelect={item.onSelect} className={cx(menuItem, item.tone === "danger" && "text-danger data-highlighted:bg-danger-soft")}>
        {content}
      </RMenu.Item>
    );
  };
  return (
    // Không modal: menu chọn nhanh, không khóa phần còn lại của trang.
    <RMenu.Root modal={false}>
      <RMenu.Trigger
        aria-label={label}
        title={label}
        className="flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-full transition-[background-color,transform] hover:bg-surface-sunken active:scale-95 lg:size-10"
      >
        <span
          aria-hidden
          data-initials={name ? initials(name) : undefined}
          className="flex size-8 items-center justify-center rounded-full bg-accent font-display text-sm font-semibold text-accent-foreground before:content-[attr(data-initials)] [&_svg]:size-5"
        >
          {!name && <UserIcon weight="bold" />}
        </span>
      </RMenu.Trigger>
      <RMenu.Portal>
        <RMenu.Content
          aria-label={label}
          align="end"
          sideOffset={6}
          collisionPadding={8}
          className="z-modal max-h-[var(--radix-dropdown-menu-content-available-height)] w-72 origin-top overflow-y-auto rounded-lg border border-border bg-surface-raised p-1 text-foreground shadow-box-3 data-[state=open]:animate-lid-open"
        >
          {heading && <RMenu.Label className="px-3 pt-2 pb-1 font-display text-sm font-semibold">{heading}</RMenu.Label>}
          {normal.map(entry)}
          {preferences.map((preference) => (
            <div key={preference.label}>
              <RMenu.Separator className="my-1 h-px bg-border" />
              <RadioSection label={preference.label} choice={preference.choice} />
            </div>
          ))}
          {danger.length > 0 && <RMenu.Separator className="my-1 h-px bg-border" />}
          {danger.map(entry)}
        </RMenu.Content>
      </RMenu.Portal>
    </RMenu.Root>
  );
};
