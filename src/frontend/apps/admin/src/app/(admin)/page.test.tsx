import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { useStepUp } from "@/features/auth/components/StepUpProvider";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { type Section, sections } from "@/features/shell/components/Sections";
import type { Session } from "@/shared/model/session";
import AdminLayout from "./layout";
import HomePage from "./page";

const state = vi.hoisted(() => ({ session: undefined as unknown }));
vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => undefined }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));

// cmdk đo danh sách bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const router = { replace: vi.fn(), refresh: vi.fn(), push: vi.fn() };
vi.mock("next/navigation", () => ({
  useRouter: () => router,
  usePathname: () => "/",
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const fake: Section[] = [
  { href: "/staff", label: "Nhân viên", description: "Tạo tài khoản, giao vai trò.", permission: "identity.staff.read", icon: null },
  { href: "/roles", label: "Vai trò", description: "Xem và sửa quyền.", permission: "identity.role.read", icon: null },
  { href: "/audit", label: "Nhật ký", description: "Ai đã làm gì, lúc nào.", permission: "identity.audit.read", icon: null },
];
const real = [...sections];

const signedIn = (permissions: string[]): Session => ({
  state: "signed_in",
  user: {
    id: "1",
    email: "anh@minibox.test",
    displayName: "Đức Ánh",
    kind: "staff",
    permissions,
    roles: [
      { code: "warehouse", name: "Nhân viên kho", farms: [], warehouses: ["kho-hn"] },
      { code: "qc", name: "QC và bảo hành", farms: [], warehouses: [] },
    ],
    mfaEnabled: true,
  },
});

beforeEach(() => {
  sections.splice(0, sections.length, ...fake);
  vi.stubGlobal("fetch", vi.fn());
});
afterEach(() => {
  cleanup();
  sections.splice(0, sections.length, ...real);
  vi.unstubAllGlobals();
});

const open = async () => render(await AdminLayout({ children: await HomePage() }));
const menu = () =>
  within(screen.getByRole("navigation", { name: "Điều hướng quản trị" }))
    .getAllByRole("link")
    .map((a) => [a.textContent, a.getAttribute("href")]);
const cards = () => within(screen.getByRole("main")).queryAllByRole("link");

test("đủ quyền: menu có ba mục quản trị và trang chủ có ba thẻ", async () => {
  state.session = signedIn(fake.map((s) => s.permission));
  await open();
  expect(screen.getByRole("heading", { level: 1, name: "Xin chào, Đức Ánh" })).toBeTruthy();
  expect(screen.getByText("Nhân viên kho, QC và bảo hành")).toBeTruthy();
  expect(menu()).toEqual([["Trang chủ", "/"], ["Nhân viên", "/staff"], ["Vai trò", "/roles"], ["Nhật ký", "/audit"]]);
  expect(screen.getByRole("button", { name: "Quản trị" })).toBeTruthy();
  expect(cards().map((a) => [a.getAttribute("href"), a.textContent])).toEqual(fake.map((s) => [s.href, `${s.label}${s.description}`]));
  expect(screen.queryByText("Chưa có mục nào cho vai trò của bạn")).toBeNull();
});

test("một quyền: chỉ hiện mục và thẻ của quyền đó", async () => {
  state.session = signedIn(["identity.role.read"]);
  await open();
  expect(menu()).toEqual([["Trang chủ", "/"], ["Vai trò", "/roles"]]);
  expect(cards().map((a) => a.getAttribute("href"))).toEqual(["/roles"]);
});

test("không quyền: chỉ Trang chủ và trạng thái trống", async () => {
  state.session = signedIn([]);
  await open();
  expect(menu()).toEqual([["Trang chủ", "/"]]);
  expect(cards()).toEqual([]);
  expect(screen.getByText("Chưa có mục nào cho vai trò của bạn")).toBeTruthy();
  expect(screen.getByText("Các mục sẽ hiện ở đây khi tính năng được bật và bạn có quyền dùng.")).toBeTruthy();
});

test("layout bọc trang con trong StepUpProvider", async () => {
  state.session = signedIn([]);
  const Probe = () => {
    useStepUp();
    return <p>trang con</p>;
  };
  render(await AdminLayout({ children: <Probe /> }));
  expect(within(screen.getByRole("main")).getByText("trang con")).toBeTruthy();
});

test.each(["anonymous", "mfa_required", "mfa_setup_required"])("phiên %s: layout và trang chủ đều về /login", async (s) => {
  state.session = { state: s };
  await expect(AdminLayout({ children: null })).rejects.toThrow("redirect /login");
  await expect(HomePage()).rejects.toThrow("redirect /login");
});

test("trang không đủ quyền: báo lý do và có đường về trang chủ", () => {
  render(<Forbidden />);
  expect(screen.getByRole("heading", { level: 1, name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(screen.getByText("Cần thêm quyền")).toBeTruthy();
  expect(screen.getByText("Nhờ quản trị viên giao vai trò phù hợp rồi tải lại trang.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Về trang chủ" }).getAttribute("href")).toBe("/");
});
