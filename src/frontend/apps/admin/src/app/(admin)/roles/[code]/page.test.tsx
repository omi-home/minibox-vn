import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { PageLeafContext } from "@/features/shell/components/PageLeaf";
import RolePage from "./page";

// Radix đo ô đánh dấu bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const state = vi.hoisted(() => ({ session: undefined as unknown, result: undefined as unknown, get: undefined as unknown as ReturnType<typeof vi.fn> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const role = {
  code: "warehouse",
  name: "Nhân viên kho",
  description: "Nhập, xuất, giữ hàng",
  limitation: "Trong phạm vi kho được giao.",
  permissions: ["identity.staff.read"],
  holderCount: 0,
  version: 1,
  holders: [],
};
const read = "identity.role.read";
const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });
const page = () => RolePage({ params: Promise.resolve({ code: "warehouse" }) });
const leaf = vi.fn();
const view = async () => (
  <PageLeafContext.Provider value={leaf}>
    <StepUpProvider>{await page()}</StepUpProvider>
  </PageLeafContext.Provider>
);

beforeEach(() => {
  state.session = signedIn([read, "identity.role.manage"]);
  state.result = { data: role, response: { status: 200 } };
  state.get = vi.fn(async () => state.result);
});
afterEach(() => {
  cleanup();
  leaf.mockReset();
});

test("chưa đăng nhập thì về /login, không đọc vai trò", async () => {
  state.session = { state: "anonymous" };
  await expect(page()).rejects.toThrow("redirect /login");
  expect(state.get).not.toHaveBeenCalled();
});

test("thiếu identity.role.read: báo thiếu quyền, không đọc vai trò", async () => {
  state.session = signedIn(["identity.role.manage"]);
  render(await view());
  expect(screen.getByRole("heading", { level: 1, name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(leaf).not.toHaveBeenCalled();
  expect(state.get).not.toHaveBeenCalled();
});

test("đọc vai trò theo mã; có identity.role.manage thì sửa được", async () => {
  render(await view());
  expect(state.get).toHaveBeenCalledExactlyOnceWith("/api/roles/{code}", { params: { path: { code: "warehouse" } } });
  expect(screen.getByRole("heading", { level: 1, name: "Nhân viên kho" })).toBeTruthy();
  expect(leaf.mock.calls).toEqual([["Nhân viên kho"]]);
  expect(screen.getAllByRole("checkbox").map((c) => (c as HTMLButtonElement).disabled)).toEqual(Array(6).fill(false));
});

test("chỉ có identity.role.read: ô khóa", async () => {
  state.session = signedIn([read]);
  render(await view());
  expect(screen.getAllByRole("checkbox").map((c) => (c as HTMLButtonElement).disabled)).toEqual(Array(6).fill(true));
});

test("version mới sau khi tải lại: bỏ bản nháp, hiện quyền mới nhất", async () => {
  const { rerender } = render(await view());
  fireEvent.click(screen.getByRole("checkbox", { name: /^Xem vai trò/ }));
  expect(screen.getByText("Chưa lưu:")).toBeTruthy();
  state.result = { data: { ...role, permissions: ["identity.audit.read"], version: 2 }, response: { status: 200 } };
  rerender(await view());
  expect(screen.queryByText("Chưa lưu:")).toBeNull();
  expect(screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-checked"))).toEqual(["false", "false", "false", "false", "false", "true"]);
});

test.each([404, 400])("mã lạ (%i): Không tìm thấy vai trò, có đường về danh sách", async (status) => {
  state.result = { data: undefined, response: { status } };
  render(await view());
  expect(screen.getByRole("heading", { name: "Không tìm thấy vai trò" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Về danh sách" }).getAttribute("href")).toBe("/roles");
  expect(leaf).not.toHaveBeenCalled();
  expect(screen.queryByRole("checkbox")).toBeNull();
});

test("BFF lỗi thì ném lỗi để error.tsx báo", async () => {
  state.result = { data: undefined, response: { status: 503 } };
  await expect(page()).rejects.toThrow("bff-admin trả 503");
});
