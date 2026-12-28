import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { eventSchemaProblems } from "./lib/eventSchemas.mjs";
import { run } from "./lib/run.mjs";

const OASDIFF = "github.com/oasdiff/oasdiff@v1.46.0";
const ERR_LEVEL = 3;

/** majorOf đọc số major của `info.version` trong một file OpenAPI. */
function majorOf(file) {
  const m = /^info:[\s\S]*?\bversion:\s*["']?(\d+)/m.exec(readFileSync(file, "utf8"));
  return m ? Number(m[1]) : 0;
}

/**
 * checkBreaking trả danh sách thay đổi phá vỡ giữa hai file OpenAPI.
 * Trả rỗng khi chưa có bản cũ (`baseFile` null) hoặc khi major được tăng.
 * @param {string | null} baseFile
 * @param {string} headFile
 * @returns {Promise<string[]>}
 */
export async function checkBreaking(baseFile, headFile) {
  if (baseFile === null || majorOf(headFile) > majorOf(baseFile)) return [];
  let out = "";
  const code = await run("go", ["run", OASDIFF, "breaking", baseFile, headFile, "-f", "json"], {
    onStdout: (s) => (out += s),
  });
  if (code !== 0) throw new Error(`oasdiff thất bại (mã ${code})`);
  const items = JSON.parse(out.trim() || "[]");
  return items.filter((i) => i.level === ERR_LEVEL).map((i) => `${i.operation} ${i.path}: ${i.text}`);
}

/** gitShow trả nội dung file ở `origin/develop`, hoặc null khi file chưa có ở đó. */
async function gitShow(rel, root) {
  let out = "";
  const code = await run("git", ["show", `origin/develop:${rel}`], { cwd: root, onStdout: (s) => (out += s) });
  return code === 0 ? out : null;
}

/** gitTreeFiles liệt kê tên file trực tiếp dưới `dir` ở `origin/develop`. */
async function gitTreeFiles(dir, root) {
  let out = "";
  await run("git", ["ls-tree", "-r", "--name-only", "origin/develop", "--", dir], {
    cwd: root,
    onStdout: (s) => (out += s),
  });
  const prefix = `${dir}/`;
  return out
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l.startsWith(prefix))
    .map((l) => l.slice(prefix.length))
    .filter((n) => n !== "" && !n.includes("/"));
}

const BAD_JSON = Symbol("badJson");
/** parseEvent đọc một schema sự kiện, trả BAD_JSON khi JSON hỏng. */
function parseEvent(text) {
  try {
    return JSON.parse(text);
  } catch {
    return BAD_JSON;
  }
}

/**
 * checkEvents trả các thay đổi phá vỡ của schema sự kiện giữa `origin/develop`
 * và thư mục `contracts/events` hiện tại.
 * @param {string} root
 * @returns {Promise<string[]>}
 */
export async function checkEvents(root) {
  const dir = "contracts/events";
  const localDir = path.join(root, dir);
  const local = existsSync(localDir) ? readdirSync(localDir) : [];
  const names = [...new Set([...(await gitTreeFiles(dir, root)), ...local])].sort();
  const problems = [];
  for (const name of names) {
    const baseText = await gitShow(`${dir}/${name}`, root);
    const base = baseText === null ? null : parseEvent(baseText);
    const localFile = path.join(localDir, name);
    const head = existsSync(localFile) ? parseEvent(readFileSync(localFile, "utf8")) : null;
    if (base === BAD_JSON) problems.push(`${name}: JSON ở develop không hợp lệ`);
    else if (head === BAD_JSON) problems.push(`${name}: JSON không hợp lệ`);
    else problems.push(...eventSchemaProblems(name, base, head));
  }
  return problems;
}

/** staleClient sinh lại client TS và cho biết file đã commit có khác bản sinh ra không. */
async function staleClient(root) {
  const fe = path.join(root, "src", "frontend");
  const gen = "packages/api-clients/src/bff-admin.gen.ts";
  const steps = [
    ["install", "--frozen-lockfile"],
    ["--filter", "@minibox/api-clients", "generate"],
  ];
  for (const args of steps) if ((await run("pnpm", args, { cwd: fe })) !== 0) throw new Error(`pnpm ${args[0]} thất bại`);
  return (await run("git", ["diff", "--exit-code", "--", gen], { cwd: fe })) !== 0;
}

async function main() {
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
  const dir = path.join(root, "contracts", "openapi");
  const tmp = mkdtempSync(path.join(tmpdir(), "contracts-"));
  const problems = [];
  try {
    for (const f of readdirSync(dir).filter((n) => n.endsWith(".yaml"))) {
      const text = await gitShow(`contracts/openapi/${f}`, root);
      let base = null;
      if (text !== null) {
        base = path.join(tmp, f);
        writeFileSync(base, text);
      }
      for (const p of await checkBreaking(base, path.join(dir, f))) problems.push(`${f}: ${p}`);
    }
    problems.push(...(await checkEvents(root)));
    if (await staleClient(root)) problems.push("client TS đã commit khác bản sinh lại từ hợp đồng (chạy `pnpm generate`)");
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
  problems.forEach((p) => console.error(p));
  return problems.length ? 1 : 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().then(
    (c) => process.exit(c),
    (e) => {
      console.error(e.message);
      process.exit(1);
    },
  );
}
