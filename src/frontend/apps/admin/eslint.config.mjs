import config from "@minibox/config/eslint";

/** File test được phép import và gọi mọi thứ để dựng giả lập. */
const tests = ["**/*.test.{ts,tsx}"];

const api = "(^|/)api/";
const components = "(^|/)components/";
const upperLayers = "(^|/)(use-cases|api|components)/";
const frameworks = "^(react|react-dom|next)(/|$)";
const anyFeature = "^@/features/";
const featureUseCases = "^@/features/[^/]+/use-cases/";
const featureCalls = "^@/features/[^/]+/(use-cases|api)/";
const twoUp = "^\\.\\./\\.\\./";

/** Khối luật cấm các file thuộc `files` import đường dẫn khớp `regexes`, kèm câu báo `message`. */
const layer = (files, regexes, message) => ({
  files,
  ignores: tests,
  rules: { "no-restricted-imports": ["error", { patterns: regexes.map((regex) => ({ regex, message })) }] },
});

/**
 * Cấu hình ESLint của app admin: cấu hình chung cộng luật chặn đặt sai lớp.
 * Các khối `layer` không được trùng file: khối sau sẽ thay hẳn danh sách cấm của khối trước.
 */
export default [
  ...config,
  layer(["src/app/**", "src/proxy.ts"], [api], "app/ và proxy.ts không gọi api trực tiếp: đi qua use-cases."),
  layer(
    ["src/features/*/components/**"],
    [api, featureUseCases, twoUp],
    "components lấy dữ liệu qua use-cases của chính tính năng (import tương đối); với tính năng khác chỉ dùng model và components. Khác tính năng hoặc shared thì import bằng @/.",
  ),
  layer(
    ["src/features/*/use-cases/**", "src/features/*/api/**"],
    [components, featureCalls, twoUp],
    "use-cases và api không import components, cũng không dùng use-cases hay api của tính năng khác: chỉ dùng model của tính năng đó. Khác tính năng hoặc shared thì import bằng @/.",
  ),
  layer(
    ["src/features/*/model/**"],
    [upperLayers, frameworks, twoUp],
    "model chỉ chứa kiểu và hàm thuần: phần cần React, Next, api hay giao diện đặt ở use-cases hoặc components. Khác tính năng hoặc shared thì import bằng @/.",
  ),
  layer(
    ["src/shared/model/**"],
    [upperLayers, frameworks, anyFeature],
    "shared/model chỉ chứa kiểu và hàm thuần: không import lớp khác, React, Next hay tính năng.",
  ),
  layer(
    ["src/shared/components/**"],
    [api, anyFeature],
    "shared/components lấy dữ liệu qua shared/use-cases, không gọi api và không import tính năng.",
  ),
  layer(
    ["src/shared/use-cases/**", "src/shared/api/**"],
    [components, anyFeature],
    "shared/use-cases và shared/api không import components hay tính năng.",
  ),
  {
    files: ["**/*.{js,mjs,ts,tsx}"],
    ignores: [...tests, "**/api/**"],
    rules: {
      "no-restricted-globals": ["error", { name: "fetch", message: "Chỉ lớp api/ được gọi fetch: đi qua use-cases rồi tới api." }],
    },
  },
];
