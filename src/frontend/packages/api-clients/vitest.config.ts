import { defineConfig } from "vitest/config";

/** Cấu hình Vitest cho gói client API: chạy test trong `src/` bằng môi trường Node. */
export default defineConfig({
  test: {
    environment: "node",
    include: ["src/**/*.test.ts"],
  },
});
