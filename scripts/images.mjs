import { existsSync, readdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { run } from "./lib/run.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

/**
 * imageList liệt kê các image cần dựng: tên, Dockerfile (từ gốc repo) và build-arg.
 * Mỗi service có `src/backend/services/<svc>/cmd/<svc>/main.go` thành một image
 * `minibox/<svc>` (dấu `_` đổi thành `-`); service chưa có `main.go` bị bỏ qua.
 * Hai image `bff-admin` và `admin` giữ nguyên, đứng sau các service.
 * @param {string} [rootDir] gốc repo để quét services; mặc định là gốc của repo này
 * @returns {{name: string, dockerfile: string, args: Record<string, string>}[]}
 */
export function imageList(rootDir = root) {
  const servicesDir = path.join(rootDir, "src/backend/services");
  const services = existsSync(servicesDir)
    ? readdirSync(servicesDir)
        .filter((svc) => existsSync(path.join(servicesDir, svc, "cmd", svc, "main.go")))
        .sort()
    : [];
  return [
    ...services.map((svc) => ({
      name: `minibox/${svc.replaceAll("_", "-")}`,
      dockerfile: "src/backend/Dockerfile",
      args: { CMD: `services/${svc}/cmd/${svc}` },
    })),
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
