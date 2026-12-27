import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import MePage from "./page";

const state = vi.hoisted(() => ({ session: undefined as unknown }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));
vi.mock("@/features/profile/components/PasswordForm", () => ({ PasswordForm: () => <section aria-label="Đổi mật khẩu" /> }));

const user = {
  id: "11111111-1111-4111-8111-111111111111",
  email: "anh@minibox.test",
  displayName: "Đỗ Ánh",
  kind: "staff",
  permissions: [],
  mfaEnabled: true,
  roles: [
    { code: "owner", name: "Chủ shop", farms: [], warehouses: [] },
    { code: "warehouse", name: "Nhân viên kho", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
    { code: "qc", name: "QC và bảo hành", farms: ["farm-bac-ninh"], warehouses: ["kho-hn"] },
  ],
};
const signedIn = (overrides: Partial<typeof user> = {}) => ({ state: "signed_in", user: { ...user, ...overrides } });
const open = async () => render(await MePage());

beforeEach(() => {
  state.session = signedIn();
});
afterEach(cleanup);

test("chưa đăng nhập thì về /login", async () => {
  state.session = { state: "anonymous" };
  await expect(MePage()).rejects.toThrow("redirect /login");
});

test("hiện tên, email, MFA và đủ các vai trò kèm phạm vi, đúng thứ tự", async () => {
  await open();
  expect(screen.getByText("Đỗ Ánh")).toBeTruthy();
  expect(screen.getByText("anh@minibox.test")).toBeTruthy();
  expect(screen.getByText("Đã bật")).toBeTruthy();
  const roles = within(screen.getByRole("list")).getAllByRole("listitem");
  expect(roles.map((li) => li.textContent)).toEqual(["Chủ shop: Toàn hệ thống", "Nhân viên kho: kho-hn, kho-hcm", "QC và bảo hành: farm-bac-ninh, kho-hn"]);
  expect(screen.getByRole("heading", { name: "Đổi mật khẩu" })).toBeTruthy();
  expect(screen.getByRole("region", { name: "Đổi mật khẩu" })).toBeTruthy();
});

test("chưa có vai trò thì báo chưa giao, chưa bật MFA thì báo chưa bật", async () => {
  state.session = signedIn({ roles: [], mfaEnabled: false });
  await open();
  expect(screen.getByText("Chưa giao vai trò nào.")).toBeTruthy();
  expect(screen.queryByRole("list")).toBeNull();
  expect(screen.getByText("Chưa bật")).toBeTruthy();
});
