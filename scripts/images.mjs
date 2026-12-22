import path from "node:path";
import { fileURLToPath } from "node:url";
import { run } from "./lib/run.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

/**
 * imageList liệt kê các image cần dựng: tên, Dockerfile (từ gốc repo) và build-arg.
 * @returns {{name: string, dockerfile: string, args: Record<string, string>}[]}
 */
export function imageList() {
  return [
    { name: "minibox/identity", dockerfile: "src/backend/Dockerfile", args: { CMD: "services/identity/cmd/identity" } },
    { name: "minibox/bff-admin", dockerfile: "src/backend/Dockerfile", args: { CMD: "bff/admin/cmd/bff-admin" } },
    { name: "minibox/admin", dockerfile: "src/frontend/Dockerfile", args: {} },
  ];
}

/** main dựng lần lượt từng image với context là gốc repo; dừng ở image lỗi đầu tiên. */
async function main(argv) {
  const i = argv.indexOf("--tag");
  const tag = i >= 0 ? argv[i + 1] : "latest";
  if (!tag) throw new Error("--tag cần một giá trị");
  for (const img of imageList()) {
    const buildArgs = Object.entries(img.args).flatMap(([k, v]) => ["--build-arg", `${k}=${v}`]);
    const code = await run("docker", ["build", "-f", img.dockerfile, "-t", `${img.name}:${tag}`, ...buildArgs, "."], { cwd: root });
    if (code !== 0) return code;
  }
  return 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).then(
    (c) => process.exit(c),
    (e) => {
      console.error(e.message);
      process.exit(1);
    },
  );
}
