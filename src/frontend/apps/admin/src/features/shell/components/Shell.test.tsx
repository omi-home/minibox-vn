import { Toaster } from "@minibox/ui";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { PageLeaf } from "./PageLeaf";
import { type Section, sections } from "./Sections";
import { Shell } from "./Shell";

const router = { replace: vi.fn(), refresh: vi.fn(), push: vi.fn() };
let pathname = "/";
vi.mock("next/navigation", () => ({ useRouter: () => router, usePathname: () => pathname }));

// cmdk đo danh sách bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const fetchMock = vi.fn<typeof fetch>();
const fake: Section[] = [
  { href: "/staff", label: "Nhân viên", description: "a", permission: "identity.staff.read", icon: null },
  { href: "/roles", label: "Vai trò", description: "b", permission: "identity.role.read", icon: null },
];
const real = [...sections];

beforeEach(() => {
  pathname = "/";
  sections.splice(0, sections.length, ...fake);
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => {
  cleanup();
  sections.splice(0, sections.length, ...real);
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  Object.values(router).forEach((f) => f.mockReset());
});

const mount = () =>
  render(
    <>
      <Shell displayName="Mai Anh" email="mai@minibox.test" theme="system" permissions={fake.map((f) => f.permission)}>
        <p>nội dung</p>
      </Shell>
      <Toaster />
    </>,
  );
const open = () => {
  mount();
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

test("đăng xuất BFF trả lỗi thì hiện thông báo và ở lại trang", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 500 }));
  open();
  fireEvent.click(screen.getByRole("menuitem", { name: "Đăng xuất" }));
  expect(await screen.findByText("Chưa đăng xuất được")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
});

test("menu tài khoản có Hồ sơ của tôi, chọn thì sang /me", () => {
  open();
  fireEvent.click(screen.getByRole("menuitem", { name: "Hồ sơ của tôi" }));
  expect(router.push).toHaveBeenCalledWith("/me");
});

const sidebar = () => within(screen.getByRole("navigation", { name: "Điều hướng quản trị" }));
const current = () =>
  sidebar()
    .getAllByRole("link")
    .filter((a) => a.getAttribute("aria-current") === "page")
    .map((a) => a.textContent);

test.each([
  ["/", ["Trang chủ"]],
  ["/staff", ["Nhân viên"]],
  ["/staff/new", ["Nhân viên"]],
  ["/roles/technical", ["Vai trò"]],
  ["/staffing", []],
  ["/me", []],
])("ở %s thì mục hiện tại là %j", (path, expected) => {
  pathname = path;
  mount();
  expect(current()).toEqual(expected);
});

test("trang hồ sơ có tiêu đề và đường dẫn Hồ sơ của tôi", () => {
  pathname = "/me";
  mount();
  const trail = within(screen.getByRole("navigation", { name: "Đường dẫn" }));
  expect(trail.getAllByRole("link", { name: "Trang chủ" }).map((a) => a.getAttribute("href"))).toContain("/");
  expect(trail.getByText("Hồ sơ của tôi")).toBeTruthy();
  // Thanh app trên mobile.
  expect(screen.getAllByText("Hồ sơ của tôi")).toHaveLength(2);
});

const shell = (leaf?: string, permissions = fake.map((f) => f.permission)) => (
  <Shell displayName="Mai Anh" email="mai@minibox.test" theme="system" permissions={permissions}>
    {leaf ? <PageLeaf label={leaf} /> : <p>danh sách</p>}
  </Shell>
);
// Mỗi mục là [chữ, href]; dấu ngăn cách bị aria-hidden nên không tính.
const crumbs = () =>
  within(within(screen.getByRole("navigation", { name: "Đường dẫn" })).getByRole("list"))
    .getAllByRole("listitem")
    .map((li) => [li.textContent, li.querySelector("a")?.getAttribute("href") ?? null]);
const mobileTitle = () => screen.getByRole("banner").querySelector("p")?.textContent;

test.each([
  ["/staff/new", "Thêm nhân viên", "Nhân viên", "/staff"],
  ["/staff/id-anh", "Đỗ Ánh", "Nhân viên", "/staff"],
  ["/roles/warehouse", "Thủ kho Đức", "Vai trò", "/roles"],
])("ở %s: đường dẫn tới %s qua mục cha, tiêu đề mobile là mục cuối", (path, leaf, parent, href) => {
  pathname = path;
  render(shell(leaf));
  expect(crumbs()).toEqual([
    ["Trang chủ", "/"],
    [parent, href],
    [leaf, null],
  ]);
  expect(mobileTitle()).toBe(leaf);
});

test("từ trang chi tiết về danh sách thì tên cũ biến mất", () => {
  pathname = "/staff/id-anh";
  const { rerender } = render(shell("Đỗ Ánh"));
  pathname = "/staff";
  rerender(shell());
  expect(screen.queryByText("Đỗ Ánh")).toBeNull();
  expect(crumbs()).toEqual([
    ["Trang chủ", "/"],
    ["Quản trị", null],
    ["Nhân viên", null],
  ]);
  expect(mobileTitle()).toBe("Nhân viên");
});

test("chuyển thẳng giữa hai trang chi tiết thì hiện tên mới", () => {
  pathname = "/staff/id-anh";
  const { rerender } = render(shell("Đỗ Ánh"));
  pathname = "/staff/id-duc";
  rerender(shell("Lê Đức"));
  expect(screen.queryByText("Đỗ Ánh")).toBeNull();
  expect(crumbs().at(-1)).toEqual(["Lê Đức", null]);
  expect(mobileTitle()).toBe("Lê Đức");
});

test("không có mục cha trong menu thì đường dẫn bỏ mục cha", () => {
  pathname = "/staff/id-anh";
  render(shell("Đỗ Ánh", []));
  expect(crumbs()).toEqual([
    ["Trang chủ", "/"],
    ["Đỗ Ánh", null],
  ]);
});
