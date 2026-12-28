import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import RolesPage from "./page";

const state = vi.hoisted(() => ({ session: undefined as unknown, result: undefined as unknown, get: undefined as unknown as ReturnType<typeof vi.fn> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const roles = [
  { code: "owner", name: "Chủ shop", description: "Cấu hình, phân quyền", permissions: ["identity.role.read"], holderCount: 1, version: 1, holders: [] },
  { code: "warehouse", name: "Nhân viên kho", description: "Nhập, xuất, giữ hàng", permissions: [], holderCount: 0, version: 1, holders: [] },
];
const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });

beforeEach(() => {
  state.session = signedIn(["identity.role.read"]);
  state.result = { data: { items: roles }, response: { status: 200 } };
  state.get = vi.fn(async () => state.result);
});
afterEach(cleanup);

test("chưa đăng nhập thì về /login, không đọc vai trò", async () => {
  state.session = { state: "anonymous" };
  await expect(RolesPage()).rejects.toThrow("redirect /login");
  expect(state.get).not.toHaveBeenCalled();
});

test("thiếu identity.role.read: báo thiếu quyền, không đọc vai trò", async () => {
  state.session = signedIn(["identity.staff.read", "identity.audit.read"]);
  render(await RolesPage());
  expect(screen.getByRole("heading", { level: 1, name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(screen.queryByRole("table")).toBeNull();
  expect(state.get).not.toHaveBeenCalled();
});

test("có identity.role.read: đọc GET /api/roles và hiện danh sách đủ", async () => {
  render(await RolesPage());
  expect(state.get).toHaveBeenCalledExactlyOnceWith("/api/roles");
  const table = within(screen.getByRole("table", { name: "Danh sách vai trò" }));
  expect(table.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell").map((c) => c.textContent))).toEqual([
    ["Chủ shopCấu hình, phân quyền", "1/6 quyền", "1 người"],
    ["Nhân viên khoNhập, xuất, giữ hàng", "Chưa có quyền", "Chưa giao"],
  ]);
});

test("BFF lỗi thì ném lỗi để error.tsx báo", async () => {
  state.result = { data: undefined, response: { status: 500 } };
  await expect(RolesPage()).rejects.toThrow("bff-admin trả 500");
});
