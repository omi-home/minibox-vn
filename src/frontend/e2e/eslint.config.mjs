import config from "@minibox/config/eslint";

/** Cấu hình ESLint của gói e2e: cấu hình chung, bỏ qua báo cáo và trace của Playwright. */
export default [{ ignores: ["test-results/**", "playwright-report/**"] }, ...config];
