import { expect, test, type Page } from "@playwright/test";
import {
  activate,
  EMAIL,
  enterAdmin,
  enterPassword,
  expectCleanAtEveryWidth,
  expectHome,
  getApi,
  setUpMfa,
  signIn,
  signOut,
  submitPassword,
  submitRecoveryCode,
} from "./session";

/**
 * E2E quản trị nhân viên: tạo nhân viên kho → mở link ở trình duyệt khác → bật MFA → chưa có mục quản trị,
 * `/api/staff` → 403 → chủ shop thêm quyền xem nhật ký cho vai trò kho → đăng nhập lại thì thấy mục Nhật ký
 * (người chỉ được giao kho `kho-hn` thì không) → khóa nhân viên thì đăng nhập bị từ chối → nhật ký có đủ các việc
 * trên kèm trước và sau; các trang mới không cuộn ngang ở bốn cỡ màn hình và không lỗi axe nghiêm trọng.
 * Test phụ kiểm gửi trùng tạo nhân viên cùng một khóa chống trùng.
 */

/** Tên hiển thị của chủ shop: phần trước `@` của email. */
const OWNER_NAME = EMAIL.split("@")[0] ?? "";

/** Vai trò kho trong seed. */
const ROLE = "Nhân viên kho";

/** Nhân viên kho toàn hệ thống: được thấy nhật ký sau khi vai trò có quyền. */
const ANH = { name: "Trần Thị Ánh", email: "anh.tran@minibox.vn" };

/** Nhân viên kho chỉ ở `kho-hn`: quyền của vai trò không lên toàn hệ thống. */
const DUC = { name: "Đỗ Văn Đức", email: "duc.do@minibox.vn", warehouse: "kho-hn" };

/**
 * Nhân viên trong ca gửi trùng: chỉ ở `kho-hn` để kiểm phân công giới hạn, không phải toàn hệ thống.
 */
const ANH_TRUNG = { name: "Lê Thị Ánh", email: "anh.le@minibox.vn", warehouse: "kho-hn" };

/**
 * Gọi POST /api/staff từ trong trang hai lần với cùng `Idempotency-Key` và cùng nội dung.
 * @param page - Trang của chủ shop.
 * @returns Hai phản hồi kèm `status`, mã lỗi và body đã đọc thành text.
 */
async function createStaffTwice(page: Page): Promise<{
  first: { status: number; code?: string; id?: string; activationUrl?: string };
  second: { status: number; code?: string; bodyText: string };
}> {
  return page.evaluate(
    async (input: { key: string; displayName: string; email: string; warehouse: string }) => {
      const body = {
        displayName: input.displayName,
        email: input.email,
        assignments: [{ roleCode: "warehouse", warehouses: [input.warehouse] }],
      };
      const send = async () => {
        const res = await fetch("/api/staff", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "Idempotency-Key": input.key },
          body: JSON.stringify(body),
        });
        const text = await res.text();
        const parsed = (JSON.parse(text) as { code?: string; id?: string; activationUrl?: string }) ?? {};
        return { status: res.status, code: parsed.code, id: parsed.id, activationUrl: parsed.activationUrl, bodyText: text };
      };
      const first = await send();
      const second = await send();
      return { first, second };
    },
    { key: crypto.randomUUID(), displayName: ANH_TRUNG.name, email: ANH_TRUNG.email, warehouse: ANH_TRUNG.warehouse },
  );
}

/**
 * Lấy danh sách nhân viên từ API.
 * @param page - Trang của chủ shop.
 * @returns Danh sách nhân viên.
 */
async function listStaffApi(page: Page): Promise<{ id: string; displayName: string; email: string }[]> {
  return page.evaluate(async () => {
    const res = await fetch("/api/staff", { credentials: "same-origin" });
    const data = (await res.json()) as { items?: { id: string; displayName: string; email: string }[] };
    return data.items ?? [];
  });
}

/**
 * Lấy nhật ký `staff_created` của một đối tượng từ API.
 * @param page - Trang của chủ shop.
 * @returns Các dòng nhật ký khớp.
 */
async function listCreatedAuditApi(page: Page, subjectId: string): Promise<{ action: string; targetName: string; after: string[] }[]> {
  return page.evaluate(async (id) => {
    const res = await fetch(`/api/audit?action=staff_created&subjectId=${encodeURIComponent(id)}`, { credentials: "same-origin" });
    const data = (await res.json()) as { items?: { action: string; targetName: string; after: string[] }[] };
    return data.items ?? [];
  }, subjectId);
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
 * Nhân viên mở link kích hoạt, đặt mật khẩu, đăng nhập và bật MFA tới trang chủ.
 * @param page - Trang ở trình duyệt riêng của nhân viên.
 * @param email - Email của nhân viên.
 * @param link - Link kích hoạt.
 * @returns Mã khôi phục của nhân viên.
 */
async function onboard(page: Page, email: string, link: string): Promise<string[]> {
  await activate(page, link);
  await enterPassword(page, email);
  await expect(page).toHaveURL(/\/mfa\/setup$/);
  const codes = await setUpMfa(page);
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
  await signOut(page);
  await enterPassword(page, email);
  await expect(page).toHaveURL(/\/mfa$/);
  await submitRecoveryCode(page, code ?? "");
  await expectHome(page);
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

test("gửi trùng tạo nhân viên cùng khóa trả 409 giữ kết quả, một nhân viên và một dòng nhật ký", async ({ page }) => {
  await signIn(page);

  const { first, second } = await createStaffTwice(page);
  expect(first.status).toBe(201);
  expect(first.activationUrl).toMatch(/\/activate#token=/);
  expect(second.status).toBe(409);
  expect(second.code).toBe("idempotency_result_withheld");
  expect(second.bodyText).not.toContain("activate#token=");
  expect(first.id).toBeTruthy();

  const staff = await listStaffApi(page);
  const matching = staff.filter((s) => s.displayName === ANH_TRUNG.name);
  expect(matching).toHaveLength(1);
  expect(matching[0]).toEqual(expect.objectContaining({ email: ANH_TRUNG.email, id: first.id }));

  const audits = await listCreatedAuditApi(page, first.id ?? "");
  expect(audits).toHaveLength(1);
  expect(audits[0]).toEqual(
    expect.objectContaining({
      action: "staff_created",
      actorName: "chu",
      before: [],
      targetName: ANH_TRUNG.name,
      after: [`${ROLE}: ${ANH_TRUNG.warehouse}`],
    }),
  );
});
