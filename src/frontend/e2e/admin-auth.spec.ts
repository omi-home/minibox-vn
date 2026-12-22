import { AxeBuilder } from "@axe-core/playwright";
import { expect, test, type Page, type Response } from "@playwright/test";

/**
 * E2E luồng đăng nhập admin (L1): kích hoạt bằng link thật → đăng nhập → trang chủ →
 * tải lại vẫn đăng nhập → đăng xuất → `/` về `/login`; sai mật khẩu/email lạ cùng một câu;
 * link đã dùng không còn hiệu lực; không token (JWT) nào lọt ra response/storage;
 * `/login` và `/activate` không cuộn ngang ở bốn cỡ màn hình và không lỗi axe nghiêm trọng.
 *
 * Biến môi trường do `scripts/e2e.mjs` đặt: `E2E_ACTIVATION_URL` (link kích hoạt thật từ
 * `identity --create-owner`), `E2E_EMAIL`, `E2E_PASSWORD`. Thiếu thì test báo lỗi rõ ràng
 * thay vì chạy lặng lẽ không kích hoạt được gì.
 */
const ACTIVATION_URL = process.env.E2E_ACTIVATION_URL ?? "";
const EMAIL = process.env.E2E_EMAIL ?? "chu@minibox.vn";
const PASSWORD = process.env.E2E_PASSWORD ?? "";

/** Tên hiển thị mặc định của chủ shop: phần trước `@` của email (identity --create-owner không truyền --name). */
const DISPLAY_NAME = EMAIL.split("@")[0] ?? "";

/** Các cỡ màn hình phải kiểm tra không cuộn ngang (trang đăng nhập và kích hoạt). */
const VIEWPORTS = [360, 768, 1280, 1920] as const;

/**
 * Mở link kích hoạt thật và đặt mật khẩu; xong được chuyển tới `/login?activated=1`.
 * @param page - Trang trình duyệt.
 */
async function activate(page: Page): Promise<void> {
  expect(ACTIVATION_URL, "thiếu E2E_ACTIVATION_URL: chạy qua `node scripts/e2e.mjs`").toMatch(/^https?:\/\//);
  expect(PASSWORD.length).toBeGreaterThanOrEqual(10);
  await page.goto(ACTIVATION_URL);
  await page.getByLabel(/Mật khẩu mới/).fill(PASSWORD);
  await page.getByLabel(/Nhập lại mật khẩu/).fill(PASSWORD);
  await page.getByRole("button", { name: "Đặt mật khẩu" }).click();
  await expect(page).toHaveURL(/\/login\?activated=1$/);
  await expect(page.getByText("Đã đặt mật khẩu. Hãy đăng nhập.")).toBeVisible();
}

/**
 * Đăng nhập bằng email và mật khẩu rồi vào trang chủ thấy lời chào.
 * @param page - Trang trình duyệt.
 * @param password - Mật khẩu (mặc định đúng).
 */
async function signIn(page: Page, password: string = PASSWORD): Promise<void> {
  await page.goto("/login");
  await page.getByLabel(/Email/).fill(EMAIL);
  await page.getByLabel(/Mật khẩu/).fill(password);
  await page.getByRole("button", { name: "Đăng nhập" }).click();
  await expect(page.getByRole("heading", { level: 1, name: new RegExp(`Xin chào,`) })).toBeVisible();
}

/**
 * Trả các chuỗi nghi là JWT (`eyJ...`) xuất hiện trong body của mọi response đã thấy.
 * Access token ES256 luôn bắt đầu `eyJ`, nên tìm tiền tố này là đủ để bắt token lọt ra ngoài.
 * @param responses - Các response thu thập trong lúc chạy trang.
 * @returns Các đoạn chứa `eyJ` (rỗng khi sạch).
 */
async function jwtLeaks(responses: Response[]): Promise<string[]> {
  const leaks: string[] = [];
  for (const res of responses) {
    const body = await res.text().catch(() => "");
    if (body.includes("eyJ")) leaks.push(res.url());
  }
  return leaks;
}

test.describe("admin auth", () => {
  test.beforeAll(async ({ browser }) => {
    // Kích hoạt đúng một lần bằng link thật: token dùng một lần nên các test sau đăng nhập lại bằng tài khoản đã kích hoạt.
    const page = await browser.newPage();
    await activate(page);
    await page.close();
  });

  test("kích hoạt bằng link thật → đăng nhập → thấy lời chào → tải lại vẫn đăng nhập → đăng xuất → `/` về `/login`", async ({ page }) => {
    const responses: Response[] = [];
    page.on("response", (r) => responses.push(r));

    await signIn(page);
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
    expect(await jwtLeaks(responses)).toEqual([]);

    // Tải lại trang vẫn đăng nhập (phiên nằm ở cookie HttpOnly phía BFF).
    await page.reload();
    await expect(page.getByRole("heading", { level: 1 })).toContainText(`Xin chào, ${DISPLAY_NAME}`);

    // Đăng xuất qua menu tài khoản → về trang đăng nhập; vào `/` bị đẩy về `/login`.
    await page.getByRole("button", { name: /Tài khoản/ }).click();
    await page.getByRole("menuitem", { name: "Đăng xuất" }).click();
    await expect(page).toHaveURL(/\/login$/);
    await page.goto("/");
    await expect(page).toHaveURL(/\/login$/);
    await expect(page.getByRole("button", { name: "Đăng nhập" })).toBeVisible();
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
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
        expect(overflow, `cuộn ngang ${overflow}px`).toBeLessThanOrEqual(0);

        const results = await new AxeBuilder({ page }).analyze();
        const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
        expect(serious.map((v) => `${v.id} (${v.impact}): ${v.help}`)).toEqual([]);
      });
    }
  }
});
