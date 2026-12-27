import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import StaffPage from "@/app/(admin)/staff/page";
import { StaffList, type StaffRow } from "./StaffList";

const state = vi.hoisted(() => ({ session: undefined as unknown, result: undefined as unknown, get: undefined as unknown as ReturnType<typeof vi.fn> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const assignment = (roleCode: string, roleName: string, warehouses: string[] = []) => ({ roleCode, roleName, farms: [], warehouses });
const staff: StaffRow[] = [
  { id: "1", displayName: "Đỗ Ánh", email: "anh@minibox.test", status: "active", mfaEnabled: true, lastSignInAt: "2026-12-23T01:12:00Z", assignments: [assignment("owner", "Chủ shop")] },
  { id: "2", displayName: "Trần Bình", email: "binh@minibox.test", status: "active", mfaEnabled: false, assignments: [assignment("warehouse", "Nhân viên kho", ["kho-hn"]), assignment("qc", "QC và bảo hành")] },
  { id: "3", displayName: "Lê Chi", email: "chi@minibox.test", status: "locked", mfaEnabled: true, assignments: [assignment("warehouse", "Nhân viên kho", ["kho-hcm"])] },
  { id: "4", displayName: "Phạm Dung", email: "dung@minibox.test", status: "pending", mfaEnabled: false, assignments: [] },
];
const roles = [
  { code: "owner", name: "Chủ shop" },
  { code: "warehouse", name: "Nhân viên kho" },
];

const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });

beforeEach(() => {
  state.session = signedIn(["identity.staff.read"]);
  state.result = { data: { items: staff }, response: { status: 200 } };
  state.get = vi.fn(async () => state.result);
});
afterEach(cleanup);

const table = () => within(screen.getByRole("table", { name: "Danh sách nhân viên" }));
const rows = () =>
  table()
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("cell").map((c) => c.textContent));
const names = () => table().getAllByRole("link").map((a) => a.textContent);
const search = (value: string) => fireEvent.change(screen.getByRole("searchbox", { name: "Tìm theo tên hoặc email" }), { target: { value } });
const choose = (label: string, value: string) => fireEvent.change(screen.getByRole("combobox", { name: label }), { target: { value } });
const options = (label: string) =>
  within(screen.getByRole("combobox", { name: label }))
    .getAllByRole("option")
    .map((o) => [o.getAttribute("value"), o.textContent]);

test("bảng hiện vai trò, trạng thái, hai lớp và lần đăng nhập; chưa đăng nhập lần nào là Chưa có", () => {
  render(<StaffList staff={staff} roles={roles} canCreate={false} />);
  expect(screen.getByText("4 tài khoản")).toBeTruthy();
  expect(rows()).toEqual([
    ["Đỗ Ánhanh@minibox.test", "Chủ shop", "Đang hoạt động", "Đã bật", "08:12 23/12/2026"],
    ["Trần Bìnhbinh@minibox.test", "Nhân viên kho, QC và bảo hành", "Đang hoạt động", "Chưa bật", "Chưa có"],
    ["Lê Chichi@minibox.test", "Nhân viên kho", "Đã khóa", "Đã bật", "Chưa có"],
    ["Phạm Dungdung@minibox.test", "Chưa giao", "Chờ kích hoạt", "Chưa bật", "Chưa có"],
  ]);
  expect(table().getByRole("link", { name: "Trần Bình" }).getAttribute("href")).toBe("/staff/2");
});

test.each([
  ["tran binh", ["Trần Bình"]],
  ["do anh", ["Đỗ Ánh"]],
  ["CHI@minibox", ["Lê Chi"]],
])("tìm %s không phân biệt dấu và hoa thường, theo tên hoặc email", (q, expected) => {
  render(<StaffList staff={staff} roles={roles} canCreate={false} />);
  search(q);
  expect(names()).toEqual(expected);
});

test("lọc theo trạng thái và vai trò kết hợp", () => {
  render(<StaffList staff={staff} roles={roles} canCreate={false} />);
  expect(options("Trạng thái")).toEqual([["", "Tất cả trạng thái"], ["active", "Đang hoạt động"], ["pending", "Chờ kích hoạt"], ["locked", "Đã khóa"]]);
  expect(options("Vai trò")).toEqual([["", "Tất cả vai trò"], ["owner", "Chủ shop"], ["warehouse", "Nhân viên kho"]]);
  choose("Vai trò", "warehouse");
  expect(names()).toEqual(["Trần Bình", "Lê Chi"]);
  choose("Trạng thái", "active");
  expect(names()).toEqual(["Trần Bình"]);
  choose("Vai trò", "");
  expect(names()).toEqual(["Đỗ Ánh", "Trần Bình"]);
});

test("không khớp bộ lọc thì báo trống", () => {
  render(<StaffList staff={staff} roles={roles} canCreate={false} />);
  choose("Trạng thái", "locked");
  search("tran binh");
  expect(screen.getByRole("status").textContent).toBe("Không có nhân viên khớp bộ lọc.");
  expect(screen.queryByRole("table")).toBeNull();
});

test("nút Thêm nhân viên chỉ có khi được tạo", () => {
  render(<StaffList staff={staff} roles={roles} canCreate />);
  expect(screen.getByRole("link", { name: "Thêm nhân viên" }).getAttribute("href")).toBe("/staff/new");
  cleanup();
  render(<StaffList staff={staff} roles={roles} canCreate={false} />);
  expect(screen.queryByText("Thêm nhân viên")).toBeNull();
});

test("trang đọc GET /api/staff; bộ lọc vai trò lấy từ phân công, không trùng, theo tên", async () => {
  // Đảo thứ tự để thứ tự vai trò gặp trong dữ liệu khác thứ tự theo tên.
  state.result = { data: { items: [...staff].reverse() }, response: { status: 200 } };
  render(await StaffPage());
  expect(state.get).toHaveBeenCalledExactlyOnceWith("/api/staff");
  expect(names()).toEqual(["Phạm Dung", "Lê Chi", "Trần Bình", "Đỗ Ánh"]);
  expect(options("Vai trò")).toEqual([["", "Tất cả vai trò"], ["owner", "Chủ shop"], ["warehouse", "Nhân viên kho"], ["qc", "QC và bảo hành"]]);
});

test("trang: thiếu identity.staff.manage thì không có nút Thêm nhân viên, có thì hiện", async () => {
  render(await StaffPage());
  expect(screen.queryByText("Thêm nhân viên")).toBeNull();
  cleanup();
  state.session = signedIn(["identity.staff.read", "identity.staff.manage"]);
  render(await StaffPage());
  expect(screen.getByRole("link", { name: "Thêm nhân viên" })).toBeTruthy();
});

test("trang: thiếu identity.staff.read thì báo thiếu quyền và không đọc danh sách", async () => {
  state.session = signedIn(["identity.staff.manage"]);
  render(await StaffPage());
  expect(screen.getByRole("heading", { level: 1, name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(state.get).not.toHaveBeenCalled();
});

test("trang: chưa đăng nhập thì về /login và không đọc danh sách", async () => {
  state.session = { state: "anonymous" };
  await expect(StaffPage()).rejects.toThrow("redirect /login");
  expect(state.get).not.toHaveBeenCalled();
});

test("trang: BFF lỗi thì ném lỗi kèm mã trạng thái", async () => {
  state.result = { error: { code: "forbidden" }, response: { status: 403 } };
  await expect(StaffPage()).rejects.toThrow("bff-admin trả 403");
});
