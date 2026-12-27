import { AxeBuilder } from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import {
  ACTIVATION_URL,
  EMAIL,
  ensureActivated,
  enterAdmin,
  enterPassword,
  expectHome,
  PASSWORD,
  setUpMfa,
  signIn,
  submitRecoveryCode,
  takeRecoveryCode,
} from "./session";

/**
 * E2E luồng đăng nhập admin: kích hoạt bằng link thật → đăng nhập → bật MFA → trang chủ →
 * tải lại vẫn đăng nhập → đăng xuất → `/` về `/login`; chưa qua MFA thì không vào được trang và API;
 * mã khôi phục chỉ dùng một lần; sai mật khẩu/email lạ cùng một câu; link đã dùng không còn hiệu lực;
 * không token (JWT) nào lọt ra response/storage; `/login`, `/activate`, `/mfa`, `/mfa/setup`
 * không cuộn ngang ở bốn cỡ màn hình và không lỗi axe nghiêm trọng.
 *
 * Tài khoản dùng chung và các bước đăng nhập ở `session.ts`.
 */

/** Tên hiển thị mặc định của chủ shop: phần trước `@` của email (identity --create-owner không truyền --name). */
const DISPLAY_NAME = EMAIL.split("@")[0] ?? "";

/** Các cỡ màn hình phải kiểm tra không cuộn ngang. */
const VIEWPORTS = [360, 768, 1280, 1920] as const;

/**
 * Theo dõi body của mọi response ngay khi về (đợi tới cuối test thì body của trang đã rời đi không đọc được nữa).
 * Access token ES256 luôn bắt đầu `eyJ`, nên tìm tiền tố này là đủ để bắt token lọt ra ngoài.
 * @param page - Trang trình duyệt.
 * @returns Hàm trả URL của các response chứa `eyJ` (rỗng khi sạch).
 */
function watchJwtLeaks(page: Page): () => Promise<string[]> {
  const found: Promise<string>[] = [];
  page.on("response", (res) => {
    found.push(
      res.text().then(
        (body) => (body.includes("eyJ") ? res.url() : ""),
        () => "", // chuyển hướng không có body
      ),
    );
  });
  return async () => (await Promise.all(found)).filter(Boolean);
}

/**
 * Trang hiện tại không cuộn ngang và không có lỗi axe `serious`/`critical`.
 * @param page - Trang trình duyệt.
 */
async function expectClean(page: Page): Promise<void> {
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
async function expectCleanAtEveryWidth(page: Page): Promise<void> {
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
 * Đang ở bước MFA: mở `/staff` bị đưa về bước đó, gọi thẳng `/api/staff` bị 403.
 * @param page - Trang trình duyệt.
 * @param step - Đường dẫn của bước MFA đang đứng.
 */
async function expectHeldAtMfa(page: Page, step: "/mfa" | "/mfa/setup"): Promise<void> {
  await page.goto("/staff");
  await expect(page).toHaveURL((url) => url.pathname === step);
  // fetch trong trang để trình duyệt tự gửi cookie phiên.
  const staff = await page.evaluate(async () => {
    const res = await fetch("/api/staff");
    return { status: res.status, code: ((await res.json()) as { code?: string }).code };
  });
  expect(staff).toEqual({ status: 403, code: "mfa_required" });
}

/**
 * Đăng xuất qua menu tài khoản, về `/login`.
 * @param page - Trang trình duyệt đã đăng nhập.
 */
async function signOut(page: Page): Promise<void> {
  await page.getByRole("button", { name: /Tài khoản/ }).click();
  await page.getByRole("menuitem", { name: "Đăng xuất" }).click();
  await expect(page).toHaveURL(/\/login$/);
}

test.describe("admin auth", () => {
  test.beforeAll(async ({ browser }) => {
    // Link kích hoạt dùng một lần: các test sau đăng nhập bằng tài khoản đã kích hoạt.
    const page = await browser.newPage();
    await ensureActivated(page);
    await page.close();
  });

  // Phải đứng đầu: `/mfa/setup` chỉ tới được khi tài khoản chưa bật MFA.
  test("đăng nhập lần đầu → bật MFA → lưu mã → trang chủ → tải lại vẫn đăng nhập → đăng xuất → `/` về `/login`", async ({ page }) => {
    test.setTimeout(120_000); // quét axe ba màn ở bốn cỡ
    const jwtLeaks = watchJwtLeaks(page);

    await enterPassword(page);
    await expect(page).toHaveURL(/\/mfa\/setup$/);
    await expectHeldAtMfa(page, "/mfa/setup");
    await expect(page.getByRole("img", { name: /Mã QR/ })).toBeVisible();
    await expectCleanAtEveryWidth(page);

    await setUpMfa(page);
    await expectCleanAtEveryWidth(page);
    await enterAdmin(page);
    await expect(page.getByRole("heading", { level: 1 })).toContainText(`Xin chào, ${DISPLAY_NAME}`);

    // Sau đăng nhập: trình duyệt chỉ giữ phiên trong cookie HttpOnly; không token trong storage hay response.
    const storage = await page.evaluate(() => {
      const dump = (s: Storage) => Object.entries(s).map(([k, v]) => `${k}=${v}`).join("\n");
      return { cookie: document.cookie, local: dump(localStorage), session: dump(sessionStorage) };
    });
    expect(storage.cookie, "document.cookie không được chứa phiên (cookie phiên là HttpOnly)").not.toContain("__Host-minibox_admin");
    expect(storage.cookie).not.toContain("eyJ");
    expect(storage.local).not.toContain("eyJ");
    expect(storage.session).not.toContain("eyJ");
    expect(storage.local).not.toMatch(/token|session|refresh/i);
    expect(storage.session).not.toMatch(/token|session|refresh/i);

    // Tải lại trang vẫn đăng nhập (phiên nằm ở cookie HttpOnly phía BFF).
    await page.reload();
    await expect(page.getByRole("heading", { level: 1 })).toContainText(`Xin chào, ${DISPLAY_NAME}`);

    // Đăng xuất → về trang đăng nhập; vào `/` bị đẩy về `/login`.
    await signOut(page);
    await page.goto("/");
    await expect(page).toHaveURL(/\/login$/);
    await expect(page.getByRole("button", { name: "Đăng nhập" })).toBeVisible();

    expect(await jwtLeaks()).toEqual([]);
  });

  test("bước nhập mã chặn trang và API; mã khôi phục dùng lần hai bị từ chối", async ({ page }) => {
    test.setTimeout(120_000);
    const jwtLeaks = watchJwtLeaks(page);

    await signIn(page);
    await signOut(page);

    const used = takeRecoveryCode();
    await enterPassword(page);
    await expect(page).toHaveURL(/\/mfa$/);
    await expectHeldAtMfa(page, "/mfa");
    await expectCleanAtEveryWidth(page);
    await submitRecoveryCode(page, used);
    await expectHome(page);
    await signOut(page);

    await enterPassword(page);
    await submitRecoveryCode(page, used);
    await expect(page.getByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.")).toBeVisible();
    await expectHeldAtMfa(page, "/mfa");

    // Mã chưa dùng vẫn vào được; lần đúng này cũng xóa bộ đếm sai cho các test sau.
    await submitRecoveryCode(page, takeRecoveryCode());
    await expectHome(page);

    expect(await jwtLeaks()).toEqual([]);
  });

  test("sai mật khẩu và email lạ hiện cùng một câu", async ({ page }) => {
    await page.goto("/login");
    await page.getByLabel(/Email/).fill(EMAIL);
    await page.getByLabel(/Mật khẩu/).fill("MatKhauSai-2026-khong-dung");
    await page.getByRole("button", { name: "Đăng nhập" }).click();
    await expect(page.getByText("Email hoặc mật khẩu không đúng.")).toBeVisible();

    await page.goto("/login");
    await page.getByLabel(/Email/).fill("khong-ton-tai@minibox.vn");
    await page.getByLabel(/Mật khẩu/).fill(PASSWORD);
    await page.getByRole("button", { name: "Đăng nhập" }).click();
    await expect(page.getByText("Email hoặc mật khẩu không đúng.")).toBeVisible();
  });

  test("link đã dùng hiện không còn hiệu lực", async ({ page }) => {
    // Mở lại đúng link cũ (token nay đã dùng ở beforeAll): form vẫn mở, gửi đặt mật khẩu bị từ chối và thay bằng cảnh báo.
    await page.goto(ACTIVATION_URL);
    await page.getByLabel(/Mật khẩu mới/).fill(PASSWORD);
    await page.getByLabel(/Nhập lại mật khẩu/).fill(PASSWORD);
    await page.getByRole("button", { name: "Đặt mật khẩu" }).click();
    await expect(page.getByText("Link không còn hiệu lực")).toBeVisible();
    await expect(page.getByText("Hãy xin cấp link mới.")).toBeVisible();
  });

  for (const path of ["/login", "/activate"] as const) {
    for (const width of VIEWPORTS) {
      test(`${path} không cuộn ngang ở ${width}px và không lỗi axe nghiêm trọng`, async ({ page }) => {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(path);
        await expectClean(page);
      });
    }
  }
});
