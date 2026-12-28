/*
 * Mẫu bố cục trang (spec §6): khung shop, đầu trang (khung admin ở admin-shell.tsx). Điều hướng theo thiết bị (BRD §5.2):
 * mobile dùng điều hướng dưới; tablet đủ chỗ cho hàng link trên; laptop trở lên có điều hướng đầy đủ (shop: header, admin: sidebar).
 */
import { ShoppingBagIcon } from "@phosphor-icons/react/ssr";
import { type ElementType, type ReactNode } from "react";
import { Logo } from "./brand";
import { BottomNav, type BottomNavItem } from "./components";
import { Breadcrumb, type BreadcrumbProps } from "./navigation";

const skip =
  "sr-only z-toast rounded-box bg-foreground px-3 py-2 text-sm font-semibold text-background focus:not-sr-only focus:fixed focus:top-3 focus:left-3";

const navLink =
  "flex h-10 items-center gap-2 rounded-box px-2 whitespace-nowrap lg:px-3 text-sm font-medium text-muted transition-colors hover:bg-surface-sunken hover:text-foreground aria-[current=page]:text-foreground [&_svg]:size-5";

/** Nhãn của {@link ShopShell} theo ngôn ngữ của trang; mặc định tiếng Việt. */
export type ShopShellLabels = {
  /** Link bỏ qua tới nội dung. */
  skip: string;
  /** Nhãn vùng điều hướng chính (header và điều hướng dưới). */
  navigation: string;
  /** Nhãn logo dẫn về trang chủ. */
  home: string;
  /** Nhãn nút giỏ theo số sản phẩm. */
  cart: (count: number) => string;
};

const defaultLabels: ShopShellLabels = {
  skip: "Bỏ qua tới nội dung",
  navigation: "Điều hướng chính",
  home: "Minibox, về trang chủ",
  cart: (count) => `Giỏ hàng, ${count} sản phẩm`,
};

/** Thuộc tính của {@link ShopShell}. */
export type ShopShellProps = {
  /** Mục điều hướng cấp cao nhất (≤ 5) của điều hướng dưới trên mobile; header từ tablet cũng dùng nếu không có `headerNav`. */
  nav: BottomNavItem[];
  /** Mục điều hướng trên header từ tablet (vd. bỏ mục Tài khoản vì đã có avatar); mặc định `nav`. */
  headerNav?: BottomNavItem[];
  /** Số sản phẩm trong giỏ. */
  cartCount?: number;
  /** Tìm kiếm (vd. {@link HeaderSearch}: ô trên thanh từ laptop, nút kính lúp dưới laptop). */
  search?: ReactNode;
  /** Nút phụ chỉ hiện từ laptop, trước giỏ (vd. đổi giao diện, ngôn ngữ và tiền tệ). */
  tools?: ReactNode;
  /** Menu tài khoản sau giỏ, mọi cỡ màn hình (vd. {@link AccountMenu}). */
  account?: ReactNode;
  /** Nội dung trang. */
  children: ReactNode;
  /** Component link (vd. `next/link`); mặc định `<a>`. */
  link?: ElementType;
  /** Đường dẫn trang chủ (theo locale); mặc định `/`. */
  homeHref?: string;
  /** Đường dẫn giỏ hàng (theo locale); mặc định `/gio-hang`. */
  cartHref?: string;
  /** Nhãn theo ngôn ngữ của trang. */
  labels?: ShopShellLabels;
  /** Nội dung footer (cột link, ngôn ngữ…); mặc định logo và một câu giới thiệu. */
  footer?: ReactNode;
};

/**
 * Khung trang shop: link bỏ qua, header dính một dòng, nội dung, footer, điều hướng dưới trên mobile. Header theo cỡ màn hình:
 * mobile có logo, nút tìm, giỏ, avatar; tablet thêm hàng điều hướng; laptop trở lên thay nút tìm bằng ô tìm và thêm `tools`.
 * Nút giỏ là đích của {@link flyToCart}.
 *
 * @param props - {@link ShopShellProps}.
 * @returns Khung trang.
 */
export const ShopShell = ({
  nav,
  headerNav = nav,
  cartCount = 0,
  search,
  tools,
  account,
  children,
  link: Link = "a",
  homeHref = "/",
  cartHref = "/gio-hang",
  labels = defaultLabels,
  footer,
}: ShopShellProps) => {
  return (
    <div className="flex min-h-dvh flex-col">
      <a href="#noi-dung" className={skip}>
        {labels.skip}
      </a>
      <header className="sticky top-0 z-sticky border-b border-border bg-background/85 backdrop-blur-md">
        <div className="mx-auto flex h-16 max-w-page items-center gap-2 px-4 sm:gap-3 lg:gap-6 lg:px-8">
          <Link href={homeHref} className="shrink-0 rounded-box text-lg">
            <Logo title={labels.home} />
          </Link>
          <nav aria-label={labels.navigation} className="hidden shrink-0 sm:block">
            <ul className="flex items-center gap-1">
              {headerNav.map((i) => (
                <li key={i.href}>
                  <Link href={i.href} aria-current={i.current ? "page" : undefined} className={navLink}>
                    {i.label}
                  </Link>
                </li>
              ))}
            </ul>
          </nav>
          <div className="ml-auto flex min-w-0 items-center gap-1 lg:ml-0 lg:flex-1 lg:gap-2">
            {search && <div className="flex min-w-0 lg:flex-1">{search}</div>}
            {tools && <div className="hidden items-center gap-1 lg:flex">{tools}</div>}
            <Link
              href={cartHref}
              data-cart-target
              aria-label={labels.cart(cartCount)}
              className="relative flex size-11 shrink-0 items-center justify-center rounded-box text-foreground transition-colors hover:bg-surface-sunken lg:size-10"
            >
              <ShoppingBagIcon aria-hidden className="size-6" />
              {cartCount > 0 && (
                <span aria-hidden className="absolute top-1 right-0.5 flex h-5 min-w-5 items-center justify-center rounded-full bg-primary px-1 font-mono text-[0.6875rem] font-semibold text-primary-foreground">
                  {cartCount}
                </span>
              )}
            </Link>
            {account}
          </div>
        </div>
      </header>
      <main id="noi-dung" tabIndex={-1} className="flex-1 outline-none">
        {children}
      </main>
      <footer className="border-t border-border">
        <div className="mx-auto max-w-page px-4 py-8 text-sm text-muted sm:px-6 lg:px-8">
          {footer ?? (
            <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <Logo className="text-base" title="Minibox" />
              <p>Đồ in 3D trong những chiếc hộp nhỏ.</p>
            </div>
          )}
        </div>
      </footer>
      <BottomNav label={labels.navigation} items={nav} link={Link} />
    </div>
  );
};

/** Thuộc tính của {@link PageHeader}. */
export type PageHeaderProps = {
  /** Tiêu đề trang (h1 duy nhất). */
  title: ReactNode;
  /** Mô tả một câu. */
  description?: ReactNode;
  /** Đường dẫn phía trên tiêu đề. */
  breadcrumb?: BreadcrumbProps["items"];
  /** Một hành động chính (nút primary). */
  action?: ReactNode;
};

/**
 * Đầu trang: đường dẫn, tiêu đề h1, mô tả và một hành động chính (xuống dòng dưới tiêu đề trên mobile).
 *
 * @param props - {@link PageHeaderProps}.
 * @returns Khối đầu trang.
 */
export const PageHeader = ({ title, description, breadcrumb, action }: PageHeaderProps) => {
  return (
    <div className="flex flex-col gap-3">
      {breadcrumb && <Breadcrumb items={breadcrumb} />}
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div className="flex flex-col gap-1">
          <h1 className="font-display text-2xl font-semibold text-balance sm:text-3xl">{title}</h1>
          {description && <p className="max-w-prose text-muted">{description}</p>}
        </div>
        {action && <div className="shrink-0">{action}</div>}
      </div>
    </div>
  );
};
