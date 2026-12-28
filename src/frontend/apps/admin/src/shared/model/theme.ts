/** Chế độ giao diện: theo hệ thống hoặc ép sáng/tối. */
export type ThemeMode = "system" | "light" | "dark";

/** Cookie chế độ giao diện (`light` | `dark`; thiếu = theo hệ thống); layout gốc đặt `data-theme` lúc render server. */
export const THEME_COOKIE = "minibox_theme";

/**
 * Chế độ giao diện từ giá trị cookie.
 *
 * @param value - Giá trị cookie `minibox_theme`.
 * @returns `light`/`dark` nếu hợp lệ, còn lại `system`.
 */
export function themeOf(value?: string): ThemeMode {
  return value === "light" || value === "dark" ? value : "system";
}
