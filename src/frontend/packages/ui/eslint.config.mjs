import config from "@minibox/config/eslint";
import nextPlugin from "@next/eslint-plugin-next";

/** Cấu hình ESLint của gói ui: cấu hình chung cộng luật Next.js mà mã giao diện có dùng (`@next/next/no-img-element`). */
export default [...config, { plugins: { "@next/next": nextPlugin }, rules: { "@next/next/no-img-element": "error" } }];
