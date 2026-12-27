import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { AuditLog, type AuditFilter, type AuditRow } from "./AuditLog";

const router = vi.hoisted(() => ({ push: vi.fn() }));
vi.mock("next/navigation", () => ({ useRouter: () => router }));

// cmdk đo danh sách bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const items: AuditRow[] = [
  { id: "a1", at: "2026-12-23T00:44:00Z", actorName: "Đỗ Ánh", action: "role_changed", targetName: "Kỹ thuật", before: ["identity.staff.read", "identity.audit.read"], after: ["identity.staff.read", "identity.role.read"] },
  { id: "a2", at: "2026-12-22T17:30:00Z", action: "login_failed", targetName: "duc@minibox.test", before: [], after: [] },
  { id: "a3", at: "2026-12-21T03:02:00Z", actorName: "Đỗ Ánh", action: "staff_locked", targetName: "Trần Đức", before: [], after: ["locked"] },
];
const people = [
  { id: "11111111-1111-4111-8111-111111111111", displayName: "Đỗ Ánh", email: "anh@minibox.test" },
  { id: "22222222-2222-4222-8222-222222222222", displayName: "Trần Đức", email: "duc@minibox.test" },
];
const [anh, duc] = people.map((p) => p.id);

const view = (filter: AuditFilter = {}, total = 45, rows = items) =>
  render(<AuditLog page={{ items: rows, total, pageSize: 20 }} people={people} filter={filter} />);

beforeEach(() => router.push.mockClear());
afterEach(cleanup);

const table = () => within(screen.getByRole("table", { name: "Nhật ký thao tác" }));
const trigger = (name: string) => screen.getByRole(name === "Thời gian" ? "button" : "combobox", { name });
const chooseAction = (value: string) => fireEvent.change(screen.getByRole("combobox", { name: "Thao tác" }), { target: { value } });
const day = (n: number) => within(screen.getByRole("dialog")).getByRole("button", { name: new RegExp(`ngày ${n} tháng 12`) });
const open = (action: string) => {
  fireEvent.click(table().getByRole("button", { name: action }));
  return within(screen.getByRole("dialog"));
};
const list = (title: string) => {
  const box = within(screen.getByRole("dialog")).getByRole("heading", { name: title }).parentElement as HTMLElement;
  return within(box).queryAllByRole("listitem").map((li) => li.textContent);
};

test("bảng hiện thao tác, đối tượng, người thực hiện và giờ Việt Nam; không có người thực hiện là Không xác định", () => {
  view();
  expect(screen.getByText("Chỉ xem. Không ai sửa hoặc xóa được các dòng này. Giờ Việt Nam.")).toBeTruthy();
  expect(table().getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell").map((c) => c.textContent))).toEqual([
    ["Sửa quyền vai trò", "Kỹ thuật", "Đỗ Ánh", "07:44 23/12/2026"],
    ["Đăng nhập sai", "duc@minibox.test", "Không xác định", "00:30 23/12/2026"],
    ["Khóa tài khoản", "Trần Đức", "Đỗ Ánh", "10:02 21/12/2026"],
  ]);
});

test("không có dòng nào thì báo trống và không phân trang", () => {
  view({}, 0, []);
  expect(screen.getByRole("status").textContent).toBe("Không có thao tác nào khớp bộ lọc.");
  expect(screen.queryByRole("navigation", { name: "Phân trang" })).toBeNull();
});

test("đổi trang cập nhật URL và giữ bộ lọc; về trang 1 thì bỏ page", () => {
  view({ action: "login" });
  fireEvent.click(screen.getByRole("button", { name: "Trang 2" }));
  expect(router.push).toHaveBeenLastCalledWith("/audit?page=2&action=login");
  cleanup();
  view({ page: 3, actorId: anh, from: "2026-12-01", to: "2026-12-05" });
  expect(screen.getByRole("button", { name: "Trang 3" }).getAttribute("aria-current")).toBe("page");
  fireEvent.click(screen.getByRole("button", { name: "Trang 1" }));
  expect(router.push).toHaveBeenLastCalledWith(`/audit?actorId=${anh}&from=2026-12-01&to=2026-12-05`);
});

test("một trang thì không phân trang", () => {
  view({}, 20);
  expect(screen.queryByRole("navigation", { name: "Phân trang" })).toBeNull();
  cleanup();
  view({}, 21);
  expect(screen.getByRole("button", { name: "Trang 2" })).toBeTruthy();
});

test("đổi thao tác thì về trang 1, giữ bộ lọc khác; chọn tất cả thì bỏ lọc", () => {
  view({ page: 2, actorId: anh });
  chooseAction("login");
  expect(router.push).toHaveBeenLastCalledWith(`/audit?action=login&actorId=${anh}`);
  cleanup();
  view({ page: 2, action: "login" });
  chooseAction("");
  expect(router.push).toHaveBeenLastCalledWith("/audit");
});

test("đổi người thực hiện thì về trang 1", () => {
  view({ page: 2, action: "login" });
  fireEvent.click(trigger("Người thực hiện"));
  fireEvent.click(screen.getByRole("option", { name: /Trần Đức/ }));
  expect(router.push).toHaveBeenLastCalledWith(`/audit?action=login&actorId=${duc}`);
});

test("chọn khoảng ngày và xoá khoảng ngày đều về trang 1", () => {
  view({ page: 2, from: "2026-12-01", to: "2026-12-05" });
  fireEvent.click(trigger("Thời gian"));
  fireEvent.click(day(8));
  fireEvent.click(day(10));
  fireEvent.click(screen.getByRole("button", { name: "Áp dụng" }));
  expect(router.push).toHaveBeenLastCalledWith("/audit?from=2026-12-08&to=2026-12-10");
  fireEvent.click(trigger("Thời gian"));
  fireEvent.click(screen.getByRole("button", { name: "Xoá" }));
  expect(router.push).toHaveBeenLastCalledWith("/audit");
});

test("bộ lọc hiện đúng giá trị từ URL", () => {
  view({ actorId: duc, action: "staff_locked", from: "2026-12-01", to: "2026-12-05" });
  expect(trigger("Người thực hiện").textContent).toBe("Trần Đức");
  expect((screen.getByRole("combobox", { name: "Thao tác" }) as HTMLSelectElement).value).toBe("staff_locked");
  expect(trigger("Thời gian").textContent).toBe("01/12/2026 → 05/12/2026");
});

test("không có danh sách người thì ẩn ô lọc người", () => {
  render(<AuditLog page={{ items, total: 3, pageSize: 20 }} filter={{}} />);
  expect(screen.queryByRole("combobox", { name: "Người thực hiện" })).toBeNull();
  expect(screen.getByRole("combobox", { name: "Thao tác" })).toBeTruthy();
});

test("bấm một dòng mở chi tiết: mục mới có chữ Thêm, mục mất có chữ Bỏ", () => {
  view();
  expect(screen.queryByRole("dialog")).toBeNull();
  const sheet = open("Sửa quyền vai trò");
  expect(sheet.getByRole("heading", { name: "Sửa quyền vai trò" })).toBeTruthy();
  expect(sheet.getByText("07:44 23/12/2026")).toBeTruthy();
  expect([...screen.getByRole("dialog").querySelectorAll("dt")].map((dt) => [dt.textContent, dt.nextElementSibling?.textContent])).toEqual([
    ["Người thực hiện", "Đỗ Ánh"],
    ["Đối tượng", "Kỹ thuật"],
  ]);
  expect(list("Trước")).toEqual(["Xem nhân viên", "BỏXem nhật ký"]);
  expect(list("Sau")).toEqual(["Xem nhân viên", "ThêmXem vai trò"]);
  fireEvent.click(sheet.getByRole("button", { name: "Đóng" }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("chi tiết: một bên trống ghi Không có; không người thực hiện là Không xác định", () => {
  view();
  open("Khóa tài khoản");
  expect(list("Trước")).toEqual([]);
  expect(within(screen.getByRole("dialog")).getByText("Không có")).toBeTruthy();
  expect(list("Sau")).toEqual(["ThêmĐã khóa"]);
  cleanup();
  view();
  const sheet = open("Đăng nhập sai");
  expect(sheet.getByText("Không xác định")).toBeTruthy();
  expect(sheet.getByText("Thao tác này không thay đổi dữ liệu nào cần so sánh.")).toBeTruthy();
  expect(sheet.queryByRole("heading", { name: "Trước" })).toBeNull();
});

test("URL không còn bộ lọc (nút quay lại) thì các ô về mặc định và đang ở trang 1", () => {
  const data = { items, total: 45, pageSize: 20 };
  const { rerender } = render(<AuditLog page={data} people={people} filter={{ page: 2, actorId: duc, action: "staff_locked", from: "2026-12-01", to: "2026-12-05" }} />);
  rerender(<AuditLog page={data} people={people} filter={{}} />);
  expect(trigger("Người thực hiện").textContent).toBe("Tất cả");
  expect((screen.getByRole("combobox", { name: "Thao tác" }) as HTMLSelectElement).value).toBe("");
  expect(trigger("Thời gian").textContent).toBe("Chọn khoảng ngày");
  expect(screen.getByRole("button", { name: "Trang 1" }).getAttribute("aria-current")).toBe("page");
});

test("ô lọc người và khoảng ngày chỉ theo URL, không tự giữ giá trị vừa chọn", () => {
  view();
  fireEvent.click(trigger("Người thực hiện"));
  fireEvent.click(screen.getByRole("option", { name: /Trần Đức/ }));
  expect(trigger("Người thực hiện").textContent).toBe("Tất cả");
  fireEvent.click(trigger("Thời gian"));
  fireEvent.click(screen.getByRole("button", { name: "Hôm nay" }));
  fireEvent.click(screen.getByRole("button", { name: "Áp dụng" }));
  expect(router.push).toHaveBeenCalledTimes(2);
  expect(trigger("Thời gian").textContent).toBe("Chọn khoảng ngày");
});
