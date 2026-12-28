import { spawn } from "node:child_process";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { RABBITMQ_SERVICES } from "./devSecrets.mjs";

/** ADMIN_USER là user quản trị RabbitMQ của môi trường dev. */
const ADMIN_USER = "minibox-admin";

/** GUEST_USER là user mặc định của RabbitMQ, bị xóa khi dựng quyền. */
const GUEST_USER = "guest";

/** VHOST là virtual host mà mọi user được dựng. */
const VHOST = "/";

/**
 * rabbitmqPermissions trả quyền RabbitMQ của một service trên vhost `/`:
 * tạo và ghi vào exchange, queue mang tiền tố `<svc>.`; đọc được queue của
 * chính mình và exchange sự kiện của service khác (dạng `<svc>.<Event>.v<n>`).
 * @param {string} svc
 * @returns {{ configure: string; write: string; read: string }}
 */
export function rabbitmqPermissions(svc) {
  return {
    configure: `^${svc}\\.`,
    write: `^${svc}\\.`,
    read: `^(${svc}\\..*|[a-z0-9_]+\\.[A-Z][A-Za-z0-9]*\\.v[0-9]+)$`,
  };
}

/**
 * readSecretPassword đọc file mật khẩu `<name>.password` trong dir, bỏ xuống dòng.
 * @param {string} dir
 * @param {string} name
 * @returns {Promise<string>}
 */
async function readSecretPassword(dir, name) {
  const file = `rabbitmq.${name}.password`;
  try {
    return (await readFile(path.join(dir, file), "utf8")).replace(/[\r\n]+$/, "");
  } catch (e) {
    if (e.code === "ENOENT") throw new Error(`thiếu file mật khẩu ${file}`);
    throw e;
  }
}

/**
 * rabbitmqExec chạy một lệnh (mặc định `docker exec -i <container>
 * rabbitmqctl ...` qua {@link provisionRabbitmq}), đưa input qua stdin và
 * trả mã thoát (1 khi không khởi động được). `command` là tên lệnh để chạy;
 * test truyền `process.execPath` cùng một script Node ghi lại argv và stdin.
 * @param {string} command
 * @param {string[]} args
 * @param {string} [input]
 * @returns {Promise<number>}
 */
export function rabbitmqExec(command, args, input) {
  return new Promise((resolve) => {
    const child = spawn(command, args, { stdio: ["pipe", "inherit", "inherit"], shell: false });
    child.on("error", (e) => {
      console.error(`không chạy được ${command}: ${e.message}`);
      resolve(1);
    });
    child.on("close", (code) => resolve(code ?? 1));
    child.stdin.on("error", () => {});
    child.stdin.end(input ?? "");
  });
}

/**
 * step chạy một bước rabbitmqctl và trả mã thoát; bước lỗi thì ném lỗi nêu
 * tên bước và user, không kèm mật khẩu. `change_password` trả 67 (user chưa
 * có) được trả về cho caller xử lý; mọi mã khác 0 còn lại là lỗi.
 * @param {(args: string[], input?: string) => Promise<number>} exec
 * @param {string} container
 * @param {string} user
 * @param {string[]} args
 * @param {string} [input]
 * @returns {Promise<number>}
 */
async function step(exec, container, user, args, input) {
  const command = args[0];
  let code;
  try {
    code = await exec(["exec", "-i", container, "rabbitmqctl", ...args], input);
  } catch {
    throw new Error(`bước ${command} cho user ${user} thất bại`);
  }
  if (code === 0) return 0;
  if (command === "change_password" && code === 67) return 67;
  throw new Error(`bước ${command} cho user ${user} thất bại (mã ${code})`);
}

/**
 * ensureUser dựng một user: thử `change_password` qua stdin trước; user còn
 * thiếu (mã 67) thì `add_user` với cùng stdin. Sau đó đặt tag và quyền trên
 * vhost `/`. Chạy lại không đổi kết quả.
 * @param {(args: string[], input?: string) => Promise<number>} exec
 * @param {string} container
 * @param {string} user
 * @param {string} password
 * @param {{ configure: string; write: string; read: string }} perms
 * @param {string[]} tags
 * @returns {Promise<void>}
 */
async function ensureUser(exec, container, user, password, perms, tags) {
  const input = `${password}\n`;
  if ((await step(exec, container, user, ["change_password", user], input)) === 67) {
    await step(exec, container, user, ["add_user", user], input);
  }
  await step(exec, container, user, ["set_user_tags", user, ...tags]);
  await step(exec, container, user, [
    "set_permissions",
    "--vhost",
    VHOST,
    user,
    perms.configure,
    perms.write,
    perms.read,
  ]);
}

/**
 * provisionRabbitmq dựng user và quyền RabbitMQ từ các file mật khẩu trong
 * secretsDir (`rabbitmq.admin.password`, `rabbitmq.<svc>.password` cho từng
 * service trong {@link RABBITMQ_SERVICES}), bằng `docker exec -i <container>
 * rabbitmqctl ...` trên vhost `/`: user `minibox-admin` có tag `administrator`
 * và toàn quyền, user `guest` bị xóa, mỗi service có quyền của
 * {@link rabbitmqPermissions}. Mật khẩu chỉ đi qua stdin. Chạy lại không đổi
 * kết quả; lệnh nào lỗi thì ném lỗi nêu tên bước, không lộ mật khẩu.
 * @param {string} container
 * @param {string} secretsDir
 * @param {(args: string[], input?: string) => Promise<number>} [exec]
 * @returns {Promise<void>}
 */
export async function provisionRabbitmq(container, secretsDir, exec = (args, input) => rabbitmqExec("docker", args, input)) {
  if (!/^[A-Za-z0-9][A-Za-z0-9_.-]*$/.test(container)) throw new Error(`tên container không hợp lệ: "${container}"`);
  const adminPassword = await readSecretPassword(secretsDir, "admin");
  const servicePasswords = [];
  for (const svc of RABBITMQ_SERVICES) {
    servicePasswords.push([svc, await readSecretPassword(secretsDir, svc)]);
  }

  await ensureUser(exec, container, ADMIN_USER, adminPassword, { configure: ".*", write: ".*", read: ".*" }, ["administrator"]);
  for (const [svc, password] of servicePasswords) {
    await ensureUser(exec, container, svc, password, rabbitmqPermissions(svc), []);
  }
  await step(exec, container, GUEST_USER, ["delete_user", GUEST_USER]);
}
