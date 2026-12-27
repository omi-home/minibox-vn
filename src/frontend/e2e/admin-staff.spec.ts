import { AxeBuilder } from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { EMAIL, enterAdmin, expectHome, PASSWORD, signIn, submitRecoveryCode } from "./session";
import { totp } from "./totp";

/**
 * E2E quản trị nhân viên: tạo nhân viên kho → mở link ở trình duyệt khác → bật MFA → chưa có mục quản trị,
 * `/api/staff` → 403 → chủ shop thêm quyền xem nhật ký cho vai trò kho → đăng nhập lại thì thấy mục Nhật ký
 * (người chỉ được giao kho `kho-hn` thì không) → khóa nhân viên thì đăng nhập bị từ chối → nhật ký có đủ các việc
 * trên kèm trước và sau; các trang mới không cuộn ngang ở bốn cỡ màn hình và không lỗi axe nghiêm trọng.
 *
 * `setUpMfa` của `session.ts` ghi mã khôi phục vào file của chủ shop, nên nhân viên bật MFA bằng bước riêng ở đây.
 */

/** Tên hiển thị của chủ shop: phần trước `@` của email. */
const OWNER_NAME = EMAIL.split("@")[0] ?? "";

/** Vai trò kho trong seed. */
const ROLE = "Nhân viên kho";

/** Nhân viên kho toàn hệ thống: được thấy nhật ký sau khi vai trò có quyền. */
const ANH = { name: "Trần Thị Ánh", email: "anh.tran@minibox.vn" };

/** Nhân viên kho chỉ ở `kho-hn`: quyền của vai trò không lên toàn hệ thống. */
const DUC = { name: "Đỗ Văn Đức", email: "duc.do@minibox.vn", warehouse: "kho-hn" };

/** Các cỡ màn hình phải kiểm tra không cuộn ngang. */
const VIEWPORTS = [360, 768, 1280, 1920] as const;

/**
 * Trang hiện tại không cuộn ngang và không có lỗi axe `serious`/`critical` ở cả bốn cỡ.
 * @param page - Trang trình duyệt.
 */
async function expectCleanAtEveryWidth(page: Page): Promise<void> {
  for (const width of VIEWPORTS) {
    await test.step(`${new URL(page.url()).pathname} ở ${width}px`, async () => {
      await page.setViewportSize({ width, height: 900 });
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(overflow, `cuộn ngang ${overflow}px`).toBeLessThanOrEqual(0);
      const results = await new AxeBuilder({ page }).analyze();
      const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
      expect(serious.map((v) => `${v.id} (${v.impact}): ${v.help}`)).toEqual([]);
    });
  }
}

/**
 * Chủ shop tạo một nhân viên kho rồi đóng hộp thoại link.
 * @param page - Trang của chủ shop.
 * @param staff - Tên, email và mã kho; không có mã kho là toàn hệ thống.
 * @returns Link kích hoạt và đường dẫn trang chi tiết.
 */
async function createStaff(page: Page, staff: { name: string; email: string; warehouse?: string }): Promise<{ link: string; path: string }> {
  await page.goto("/staff/new");
  await page.getByRole("textbox", { name: "Họ tên" }).fill(staff.name);
  await page.getByRole("textbox", { name: "Email" }).fill(staff.email);
  await page.getByRole("combobox", { name: "Vai trò" }).selectOption({ label: ROLE });
  if (staff.warehouse) {
    await page.getByRole("radio", { name: "Chỉ farm hoặc kho được giao" }).click();
    await page.getByRole("textbox", { name: "Mã kho" }).fill(staff.warehouse);
  }
  await page.getByRole("button", { name: "Tạo và lấy link" }).click();
  const dialog = page.getByRole("dialog", { name: `Đã tạo tài khoản ${staff.name}` });
  const link = (await dialog.locator("code").textContent()) ?? "";
  expect(link).toMatch(/\/activate#token=.+/);
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(/\/staff\/[0-9a-f-]{36}$/);
  return { link, path: new URL(page.url()).pathname };
}

/**
 * Gửi email và mật khẩu ở `/login`.
 * @param page - Trang chưa đăng nhập.
 * @param email - Email đăng nhập.
 */
async function submitPassword(page: Page, email: string): Promise<void> {
  await page.goto("/login");
  await page.getByLabel(/Email/).fill(email);
  await page.getByLabel(/Mật khẩu/).fill(PASSWORD);
  await page.getByRole("button", { name: "Đăng nhập" }).click();
}

/**
 * Nhân viên mở link kích hoạt, đặt mật khẩu, đăng nhập và bật MFA tới trang chủ.
 * @param page - Trang ở trình duyệt riêng của nhân viên.
 * @param email - Email của nhân viên.
 * @param link - Link kích hoạt.
 * @returns Mã khôi phục của nhân viên.
 */
async function onboard(page: Page, email: string, link: string): Promise<string[]> {
  await page.goto(link);
  await page.getByLabel(/Mật khẩu mới/).fill(PASSWORD);
  await page.getByLabel(/Nhập lại mật khẩu/).fill(PASSWORD);
  await page.getByRole("button", { name: "Đặt mật khẩu" }).click();
  await expect(page).toHaveURL(/\/login\?activated=1$/);

  await submitPassword(page, email);
  await expect(page).toHaveURL(/\/mfa\/setup$/);
  await page.getByText("Không quét được? Nhập khóa bằng tay").click();
  const secret = (await page.locator("details code").textContent()) ?? "";
  await page.getByRole("textbox", { name: /Mã xác thực/ }).fill(totp(secret));
  await page.getByRole("button", { name: "Bật xác thực hai lớp" }).click();
  const items = page.getByRole("list", { name: "Mã khôi phục" }).getByRole("listitem");
  await expect(items).toHaveCount(10);
  const codes = await items.allTextContents();
  await enterAdmin(page);
  return codes;
}

/**
 * Đăng xuất qua menu tài khoản rồi đăng nhập lại bằng một mã khôi phục (mã TOTP của bước 30 giây đã dùng không nhận lại).
 * @param page - Trang của nhân viên đang đăng nhập.
 * @param email - Email của nhân viên.
 * @param code - Mã khôi phục chưa dùng.
 */
async function signInAgain(page: Page, email: string, code: string | undefined): Promise<void> {
  await page.getByRole("button", { name: /^Tài khoản / }).click();
  await page.getByRole("menuitem", { name: "Đăng xuất" }).click();
  await expect(page).toHaveURL(/\/login$/);
  await submitPassword(page, email);
  await expect(page).toHaveURL(/\/mfa$/);
  await submitRecoveryCode(page, code ?? "");
  await expectHome(page);
}

/**
 * Gọi GET một API từ trong trang để trình duyệt tự gửi cookie phiên.
 * @param page - Trang đã đăng nhập.
 * @param path - Đường dẫn API.
 * @returns Mã HTTP và `code` của Problem (`undefined` khi thành công).
 */
async function getApi(page: Page, path: string): Promise<{ status: number; code?: string }> {
  return page.evaluate(async (url) => {
    const res = await fetch(url);
    return { status: res.status, code: ((await res.json()) as { code?: string }).code };
  }, path);
}

/**
 * Các mục quản trị ở thanh bên đúng bằng danh sách mong đợi.
 * @param page - Trang đã đăng nhập, cỡ laptop.
 * @param visible - Tên các mục được thấy.
 */
async function expectSections(page: Page, visible: string[]): Promise<void> {
  const nav = page.getByRole("navigation", { name: "Điều hướng quản trị" });
  await expect(nav.getByRole("link", { name: "Trang chủ" })).toBeVisible();
  for (const name of ["Nhân viên", "Vai trò", "Nhật ký"]) {
    await expect(nav.getByRole("link", { name, exact: true })).toHaveCount(visible.includes(name) ? 1 : 0);
  }
}

/**
 * Mở một dòng nhật ký và so người thực hiện, giá trị trước, giá trị sau.
 * @param page - Trang của chủ shop.
 * @param entry - Mã và nhãn thao tác, đối tượng, người thực hiện; `before`/`after` là chữ của từng mục
 * (kèm `Bỏ`/`Thêm`), mảng rỗng là `Không có`, vắng cả hai là thao tác không đổi dữ liệu.
 */
async function expectAudit(
  page: Page,
  entry: { action: string; label: string; target: string; actor: string; before?: string[]; after?: string[] },
): Promise<void> {
  await test.step(`nhật ký: ${entry.label} ${entry.target}`, async () => {
    await page.goto(`/audit?action=${entry.action}`);
    const row = page.getByRole("row").filter({ has: page.getByRole("cell", { name: entry.target, exact: true }) });
    await expect(row).toHaveCount(1);
    await expect(row.getByRole("cell").nth(2)).toHaveText(entry.actor);
    await row.getByRole("button", { name: entry.label }).click();
    const sheet = page.getByRole("dialog", { name: entry.label });
    if (!entry.before || !entry.after) {
      await expect(sheet.getByText("Thao tác này không thay đổi dữ liệu nào cần so sánh.")).toBeVisible();
      return;
    }
    for (const [title, values] of [
      ["Trước", entry.before],
      ["Sau", entry.after],
    ] as const) {
      const section = sheet.getByRole("heading", { name: title, exact: true }).locator("..");
      await expect(section.getByRole("listitem")).toHaveText(values);
      if (!values.length) await expect(section.getByText("Không có")).toBeVisible();
    }
  });
}

test("quản trị nhân viên: tạo, kích hoạt, thêm quyền cho vai trò, khóa và xem nhật ký", async ({ page, browser }) => {
  test.setTimeout(240_000); // ba trình duyệt và quét axe bảy trang ở bốn cỡ

  await signIn(page);
  const anh = await createStaff(page, ANH);
  const duc = await createStaff(page, DUC);

  const anhContext = await browser.newContext();
  const ducContext = await browser.newContext();
  const anhPage = await anhContext.newPage();
  const ducPage = await ducContext.newPage();
  const anhCodes = await onboard(anhPage, ANH.email, anh.link);
  const ducCodes = await onboard(ducPage, DUC.email, duc.link);

  await expect(anhPage.getByText("Chưa có mục nào cho vai trò của bạn")).toBeVisible();
  await expectSections(anhPage, []);
  expect(await getApi(anhPage, "/api/staff")).toEqual({ status: 403, code: "forbidden" });

  await page.goto("/roles/warehouse");
  for (const name of [ANH.name, DUC.name]) await expect(page.getByRole("link", { name })).toBeVisible();
  await page.getByRole("checkbox", { name: /Xem nhật ký/ }).click();
  await page.getByRole("button", { name: "Lưu quyền" }).click();
  await expect(page.getByText(`Đã lưu quyền của ${ROLE}`).first()).toBeVisible();

  await signInAgain(anhPage, ANH.email, anhCodes[0]);
  await expectSections(anhPage, ["Nhật ký"]);
  expect(await getApi(anhPage, "/api/audit")).toEqual({ status: 200 });
  expect(await getApi(anhPage, "/api/staff")).toEqual({ status: 403, code: "forbidden" });

  await signInAgain(ducPage, DUC.email, ducCodes[0]);
  await expectSections(ducPage, []);
  expect(await getApi(ducPage, "/api/audit")).toEqual({ status: 403, code: "forbidden" });

  await page.goto(anh.path);
  await page.getByRole("button", { name: "Khóa tài khoản", exact: true }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Khóa tài khoản", exact: true }).click();
  await expect(page.getByRole("button", { name: "Mở khóa tài khoản" })).toBeVisible();
  await expect(page.getByRole("main").getByText("Đã khóa", { exact: true })).toBeVisible();

  // Không chờ access token hết hạn: xóa cookie rồi đăng nhập lại từ đầu.
  await anhContext.clearCookies();
  await submitPassword(anhPage, ANH.email);
  await expect(anhPage.getByText("Email hoặc mật khẩu không đúng.")).toBeVisible();
  await expect(anhPage).toHaveURL(/\/login$/);
  await anhContext.close();
  await ducContext.close();

  const global = `Thêm${ROLE}: Toàn hệ thống`;
  await expectAudit(page, { action: "staff_created", label: "Tạo nhân viên", target: ANH.name, actor: OWNER_NAME, before: [], after: [global] });
  await expectAudit(page, {
    action: "staff_created",
    label: "Tạo nhân viên",
    target: DUC.name,
    actor: OWNER_NAME,
    before: [],
    after: [`Thêm${ROLE}: ${DUC.warehouse}`],
  });
  await expectAudit(page, { action: "mfa_enrolled", label: "Bật xác thực hai lớp", target: ANH.name, actor: ANH.name });
  await expectAudit(page, { action: "role_changed", label: "Sửa quyền vai trò", target: ROLE, actor: OWNER_NAME, before: [], after: ["ThêmXem nhật ký"] });
  await expectAudit(page, {
    action: "staff_locked",
    label: "Khóa tài khoản",
    target: ANH.name,
    actor: OWNER_NAME,
    before: ["BỏĐang hoạt động"],
    after: ["ThêmĐã khóa"],
  });

  for (const [path, heading] of [
    ["/staff", "Nhân viên"],
    ["/staff/new", "Thêm nhân viên"],
    [anh.path, ANH.name],
    ["/roles", "Vai trò"],
    ["/roles/warehouse", ROLE],
    ["/audit", "Nhật ký"],
    ["/me", "Đổi mật khẩu"],
  ] as const) {
    await page.goto(path);
    // `/me` không có `h1`: chờ tiêu đề thẻ đổi mật khẩu.
    await expect(page.getByRole("heading", { name: heading, exact: true })).toBeVisible();
    await expectCleanAtEveryWidth(page);
  }
});
