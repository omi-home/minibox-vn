import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { PageLeafContext } from "@/features/shell/components/PageLeaf";
import NewStaffPage from "./page";

// Radix đo nút radio bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const state = vi.hoisted(() => ({ session: undefined as unknown, get: undefined as unknown as (path: string) => Promise<unknown> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn() }),
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const get = vi.fn<(path: string) => Promise<unknown>>();
beforeEach(() => {
  get.mockResolvedValue({ data: { items: [{ code: "warehouse", name: "Nhân viên kho" }, { code: "qc", name: "QC và bảo hành" }] }, response: new Response() });
  state.get = get;
});
afterEach(() => {
  cleanup();
  get.mockReset();
  leaf.mockReset();
});

const manage = "identity.staff.manage";
const assign = "identity.assignment.manage";
const read = "identity.role.read";
const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });
const leaf = vi.fn();
const open = async () =>
  render(
    <PageLeafContext.Provider value={leaf}>
      <StepUpProvider>{await NewStaffPage()}</StepUpProvider>
    </PageLeafContext.Provider>,
  );

test("chưa đăng nhập thì về /login", async () => {
  state.session = { state: "anonymous" };
  await expect(NewStaffPage()).rejects.toThrow("redirect /login");
  expect(get).not.toHaveBeenCalled();
});

test("thiếu identity.staff.manage: báo thiếu quyền, không đọc vai trò", async () => {
  state.session = signedIn(["identity.staff.read", assign, read]);
  await open();
  expect(screen.getByRole("heading", { name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(leaf).not.toHaveBeenCalled();
  expect(get).not.toHaveBeenCalled();
});

test("đủ quyền: vai trò lấy từ GET /api/roles", async () => {
  state.session = signedIn([manage, assign, read]);
  await open();
  expect(get.mock.calls).toEqual([["/api/roles"]]);
  expect(leaf.mock.calls).toEqual([["Thêm nhân viên"]]);
  expect([...(screen.getByRole("combobox") as HTMLSelectElement).options].map((o) => o.value)).toEqual(["", "warehouse", "qc"]);
});

test.each([assign, read])("chỉ có %s: ẩn phần vai trò, không đọc vai trò", async (only) => {
  state.session = signedIn([manage, only]);
  await open();
  expect(screen.getByRole("textbox", { name: /Họ tên/ })).toBeTruthy();
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(leaf.mock.calls).toEqual([["Thêm nhân viên"]]);
  expect(get).not.toHaveBeenCalled();
});

test("BFF lỗi khi đọc vai trò: ném lỗi", async () => {
  state.session = signedIn([manage, assign, read]);
  get.mockResolvedValue({ response: new Response(null, { status: 503 }) });
  await expect(NewStaffPage()).rejects.toThrow("bff-admin trả 503");
});
