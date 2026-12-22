import config from "@minibox/config/eslint";

/** Cấu hình ESLint của app admin: cấu hình chung, bỏ qua mã Next sinh ra (`.next`, `next-env.d.ts`). */
export default [{ ignores: [".next/**", "next-env.d.ts"] }, ...config];
