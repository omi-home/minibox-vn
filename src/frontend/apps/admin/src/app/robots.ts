import type { MetadataRoute } from "next";

/**
 * Chặn mọi bot: app quản trị chỉ dành cho nhân viên.
 *
 * @returns Luật `robots.txt`.
 */
export default function robots(): MetadataRoute.Robots {
  return { rules: { userAgent: "*", disallow: "/" } };
}
