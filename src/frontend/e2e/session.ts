import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { AxeBuilder } from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { totp } from "./totp";

/**
 * Một tài khoản chủ shop dùng chung cho mọi spec. Biến môi trường do `scripts/e2e.mjs` đặt:
 * `E2E_ACTIVATION_URL` (link kích hoạt thật từ `identity --create-owner`), `E2E_EMAIL`, `E2E_PASSWORD`.
 */
export const ACTIVATION_URL = process.env.E2E_ACTIVATION_URL ?? "";

/** Email của tài khoản dùng chung. */
export const EMAIL = process.env.E2E_EMAIL ?? "chu@minibox.vn";

/** Mật khẩu đặt lúc kích hoạt. */
export const PASSWORD = process.env.E2E_PASSWORD ?? "";

/** Các cỡ màn hình phải kiểm tra không cuộn ngang. */
export const VIEWPORTS = [360, 768, 1280, 1920] as const;

/** Trạng thái của tài khoản dùng chung trong một lần chạy. */
type Account = { activated: boolean; recoveryCodes?: string[] };

/**
 * File giữ trạng thái tài khoản. Nằm trong thư mục output nên Playwright xóa khi bắt đầu lần chạy mới,
 * còn worker khởi động lại (sau một test hỏng) hay spec khác vẫn đọc được: link kích hoạt chỉ dùng một lần.
 * @returns Đường dẫn file.
 */
const accountFile = (): string => path.join(test.info().project.outputDir, "account.json");

/** @returns Trạng thái đã lưu, hoặc tài khoản chưa kích hoạt. */
function load(): Account {
  return existsSync(accountFile()) ? (JSON.parse(readFileSync(accountFile(), "utf8")) as Account) : { activated: false };
}

/** @param account - Trạng thái mới của tài khoản. */
function save(account: Account): void {
  mkdirSync(path.dirname(accountFile()), { recursive: true });
  writeFileSync(accountFile(), JSON.stringify(account));
}

/**
 * Mở link kích hoạt và đặt mật khẩu; xong thì đang ở `/login?activated=1`.
 * @param page - Trang trình duyệt chưa đăng nhập.
 * @param url - Link kích hoạt.
 */
export async function activate(page: Page, url: string): Promise<void> {
  await page.goto(url);
  await page.getByLabel(/Mật khẩu mới/).fill(PASSWORD);
  await page.getByLabel(/Nhập lại mật khẩu/).fill(PASSWORD);
  await page.getByRole("button", { name: "Đặt mật khẩu" }).click();
  await expect(page).toHaveURL(/\/login\?activated=1$/);
}

/**
 * Mở link kích hoạt thật và đặt mật khẩu, đúng một lần cho cả lần chạy.
 * @param page - Trang trình duyệt.
 */
export async function ensureActivated(page: Page): Promise<void> {
  if (load().activated) return;
  expect(ACTIVATION_URL, "thiếu E2E_ACTIVATION_URL: chạy qua `node scripts/e2e.mjs`").toMatch(/^https?:\/\//);
  expect(PASSWORD.length).toBeGreaterThanOrEqual(10);
  await activate(page, ACTIVATION_URL);
  await expect(page.getByText("Đã đặt mật khẩu. Hãy đăng nhập.")).toBeVisible();
  save({ activated: true });
}

/**
 * Gửi email và mật khẩu ở `/login`, không chờ kết quả (dùng khi có thể bị từ chối).
 * @param page - Trang trình duyệt chưa đăng nhập.
 * @param email - Email đăng nhập, mặc định tài khoản dùng chung.
 */
export async function submitPassword(page: Page, email: string = EMAIL): Promise<void> {
  await page.goto("/login");
  await page.getByLabel(/Email/).fill(email);
  await page.getByLabel(/Mật khẩu/).fill(PASSWORD);
  await page.getByRole("button", { name: "Đăng nhập" }).click();
}

/**
 * {@link submitPassword} thành công; xong thì đang ở bước MFA (`/mfa/setup` lần đầu, sau đó `/mfa`).
 * @param page - Trang trình duyệt chưa đăng nhập.
 * @param email - Email đăng nhập, mặc định tài khoản dùng chung.
 */
export async function enterPassword(page: Page, email?: string): Promise<void> {
  await submitPassword(page, email);
  await expect(page).toHaveURL(/\/mfa(\/setup)?$/);
}

/**
 * Ở `/mfa/setup`: lấy khóa và gửi mã TOTP đầu tiên. Xong thì đang ở màn mã khôi phục.
 * @param page - Trang trình duyệt đang ở `/mfa/setup`.
 * @returns 10 mã khôi phục.
 */
export async function setUpMfa(page: Page): Promise<string[]> {
  await page.getByText("Không quét được? Nhập khóa bằng tay").click();
  const secret = (await page.locator("details code").textContent()) ?? "";
  await page.getByRole("textbox", { name: /Mã xác thực/ }).fill(totp(secret));
  await page.getByRole("button", { name: "Bật xác thực hai lớp" }).click();
  const codes = page.getByRole("list", { name: "Mã khôi phục" }).getByRole("listitem");
  await expect(codes).toHaveCount(10);
  return codes.allTextContents();
}

/**
 * {@link setUpMfa} cho tài khoản dùng chung: giữ lại mã khôi phục cho các lần đăng nhập sau.
 * @param page - Trang trình duyệt đang ở `/mfa/setup`.
 */
export async function setUpOwnerMfa(page: Page): Promise<void> {
  save({ activated: true, recoveryCodes: await setUpMfa(page) });
}

/**
 * Từ màn mã khôi phục: xác nhận đã lưu mã rồi vào trang chủ.
 * @param page - Trang trình duyệt.
 */
export async function enterAdmin(page: Page): Promise<void> {
  await page.getByRole("checkbox", { name: "Tôi đã lưu các mã này" }).click();
  await page.getByRole("button", { name: "Vào trang quản trị" }).click();
  await expectHome(page);
}

/**
 * Lấy một mã khôi phục chưa dùng và bỏ nó khỏi danh sách.
 * @returns Mã khôi phục.
 * @throws Error khi chưa bật MFA hoặc đã dùng hết 10 mã.
 */
export function takeRecoveryCode(): string {
  const account = load();
  const code = account.recoveryCodes?.shift();
  if (!code) throw new Error("không còn mã khôi phục");
  save(account);
  return code;
}

/**
 * Ở `/mfa`: đổi sang nhập mã khôi phục rồi gửi.
 * @param page - Trang trình duyệt đang ở `/mfa`.
 * @param code - Mã khôi phục.
 */
export async function submitRecoveryCode(page: Page, code: string): Promise<void> {
  await page.getByRole("button", { name: "Dùng mã khôi phục" }).click();
  await page.getByRole("textbox", { name: /Mã khôi phục/ }).fill(code);
  await page.getByRole("button", { name: "Xác minh" }).click();
}

/**
 * Chờ trang chủ hiện lời chào.
 * @param page - Trang trình duyệt.
 */
export async function expectHome(page: Page): Promise<void> {
  await expect(page.getByRole("heading", { level: 1, name: /Xin chào,/ })).toBeVisible();
}

/**
 * Đăng nhập tài khoản dùng chung đã bật MFA tới trang chủ. Lần đầu của lần chạy thì kích hoạt và bật MFA;
 * các lần sau dùng mã khôi phục vì mã TOTP của bước 30 giây đã dùng không nhận lại.
 * @param page - Trang trình duyệt chưa đăng nhập.
 */
export async function signIn(page: Page): Promise<void> {
  await ensureActivated(page);
  await enterPassword(page);
  if (load().recoveryCodes) {
    await submitRecoveryCode(page, takeRecoveryCode());
    await expectHome(page);
  } else {
    await setUpOwnerMfa(page);
    await enterAdmin(page);
  }
}

/**
 * Đăng xuất qua menu tài khoản, về `/login`.
 * @param page - Trang trình duyệt đã đăng nhập.
 */
export async function signOut(page: Page): Promise<void> {
  await page.getByRole("button", { name: /^Tài khoản / }).click();
  await page.getByRole("menuitem", { name: "Đăng xuất" }).click();
  await expect(page).toHaveURL(/\/login$/);
}

/**
 * Trang hiện tại không cuộn ngang và không có lỗi axe `serious`/`critical`.
 * @param page - Trang trình duyệt.
 */
export async function expectClean(page: Page): Promise<void> {
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(overflow, `cuộn ngang ${overflow}px`).toBeLessThanOrEqual(0);

  const results = await new AxeBuilder({ page }).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id} (${v.impact}): ${v.help}`)).toEqual([]);
}

/**
 * {@link expectClean} ở cả bốn cỡ, rồi trả về cỡ ban đầu. Đổi cỡ tại chỗ để giữ bước MFA đang đứng.
 * @param page - Trang trình duyệt.
 */
export async function expectCleanAtEveryWidth(page: Page): Promise<void> {
  const original = page.viewportSize();
  for (const width of VIEWPORTS) {
    await test.step(`${new URL(page.url()).pathname} ở ${width}px`, async () => {
      await page.setViewportSize({ width, height: 900 });
      await expectClean(page);
    });
  }
  if (original) await page.setViewportSize(original);
}

/**
 * Gọi GET một API từ trong trang để trình duyệt tự gửi cookie phiên.
 * @param page - Trang trình duyệt đã qua bước mật khẩu.
 * @param path - Đường dẫn API.
 * @returns Mã HTTP và `code` của Problem (`undefined` khi thành công).
 */
export async function getApi(page: Page, path: string): Promise<{ status: number; code?: string }> {
  // fetch trong trang để trình duyệt tự gửi cookie phiên.
  return page.evaluate(async (url) => {
    const res = await fetch(url);
    return { status: res.status, code: ((await res.json()) as { code?: string }).code };
  }, path);
}
