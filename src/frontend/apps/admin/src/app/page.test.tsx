import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import HomePage from "./page";

vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => undefined }) }));
vi.mock("@/shared/bff", () => ({
  getSession: async () => ({
    state: "signed_in",
    user: {
      id: "1",
      email: "mai@minibox.test",
      displayName: "Mai Ánh",
      kind: "staff",
      permissions: ["identity.staff.read"],
      roles: [
        { code: "warehouse", name: "Nhân viên kho", farms: [], warehouses: ["kho-hn"] },
        { code: "qc", name: "QC và bảo hành", farms: [], warehouses: [] },
      ],
      mfaEnabled: true,
    },
  }),
}));

// cmdk đo danh sách bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const router = { replace: vi.fn(), refresh: vi.fn(), push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn());
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Object.values(router).forEach((f) => f.mockReset());
});

test("trang chủ: h1 chào tên, email làm mô tả, trạng thái trống và mục menu Trang chủ", async () => {
  render(await HomePage());
  expect(screen.getByRole("heading", { level: 1, name: "Xin chào, Mai Ánh" })).toBeTruthy();
  expect(screen.getAllByText("mai@minibox.test").length).toBeGreaterThan(0);
  expect(screen.getByText("Chưa có mục quản lý nào")).toBeTruthy();
  expect(screen.getByText("Các mục sẽ hiện ở đây khi tính năng được bật và bạn có quyền dùng.")).toBeTruthy();
  expect(screen.getAllByRole("link", { name: /Trang chủ/ }).length).toBeGreaterThan(0);
  expect(screen.queryByText("Tổng quan")).toBeNull();
});
