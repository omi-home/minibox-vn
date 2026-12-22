import { Toaster } from "@minibox/ui";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import HomePage from "@/app/page";
import { Shell } from "./Shell";

vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => undefined }) }));
vi.mock("@/shared/bff", () => ({
  getSession: async () => ({ state: "signed_in", user: { id: "1", email: "mai@minibox.test", displayName: "Mai Anh", kind: "staff" } }),
}));

const router = { replace: vi.fn(), refresh: vi.fn(), push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

// cmdk đo danh sách bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  Object.values(router).forEach((f) => f.mockReset());
});

const open = () => {
  render(
    <>
      <Shell displayName="Mai Anh" email="mai@minibox.test" theme="system">
        <p>nội dung</p>
      </Shell>
      <Toaster />
    </>,
  );
  fireEvent.keyDown(screen.getByRole("button", { name: "Tài khoản Mai Anh" }), { key: "Enter" });
};

test("menu tài khoản có tên, email và mục Đăng xuất", () => {
  open();
  expect(screen.getAllByText("Mai Anh").length).toBeGreaterThan(0);
  expect(screen.getAllByText("mai@minibox.test").length).toBeGreaterThan(0);
  expect(screen.getByRole("menuitem", { name: "Đăng xuất" })).toBeTruthy();
});

test("đăng xuất xong về /login", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  open();
  fireEvent.click(screen.getByRole("menuitem", { name: "Đăng xuất" }));
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login"));
  expect(fetchMock.mock.calls[0]![0]).toBe("/api/auth/logout");
});

test("đăng xuất lỗi thì hiện thông báo và ở lại trang", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("network"));
  open();
  fireEvent.click(screen.getByRole("menuitem", { name: "Đăng xuất" }));
  expect(await screen.findByText("Chưa đăng xuất được")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
});

test("trang chủ: h1 chào tên, email làm mô tả, trạng thái trống và mục menu Trang chủ", async () => {
  render(await HomePage());
  expect(screen.getByRole("heading", { level: 1, name: "Xin chào, Mai Anh" })).toBeTruthy();
  expect(screen.getAllByText("mai@minibox.test").length).toBeGreaterThan(0);
  expect(screen.getByText("Chưa có mục quản lý nào")).toBeTruthy();
  expect(screen.getByText("Các mục sẽ hiện ở đây khi tính năng được bật và bạn có quyền dùng.")).toBeTruthy();
  expect(screen.getAllByRole("link", { name: /Trang chủ/ }).length).toBeGreaterThan(0);
  expect(screen.queryByText("Tổng quan")).toBeNull();
});
