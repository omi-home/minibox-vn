import { defineConfig } from "@playwright/test";

/**
 * Cấu hình Playwright cho E2E admin.
 * `baseURL` lấy từ `E2E_BASE_URL` do `scripts/e2e.mjs` đặt (cổng admin của stack e2e);
 * khi chạy tay không có biến này thì mặc định cổng dev 3101.
 * Không retry; trace được giữ lại khi test hỏng (`retain-on-failure`) để tải lên CI xem lại.
 */
export default defineConfig({
  testDir: ".",
  testMatch: "**/*.spec.ts",
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: process.env.CI ? [["list"], ["html", { outputFolder: "playwright-report", open: "never" }]] : "list",
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://localhost:3101",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [{ name: "chromium", use: { browserName: "chromium" } }],
});
