import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { PageLeafContext } from "@/features/shell/components/PageLeaf";
import StaffDetailPage from "./page";

const state = vi.hoisted(() => ({ session: undefined as unknown, get: undefined as unknown as (path: string, init?: unknown) => Promise<unknown> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const staff = { id: "id-anh", displayName: "Đỗ Ánh", email: "anh@minibox.test", status: "active", mfaEnabled: true, version: 7, assignments: [] };
const roles = [
  { code: "warehouse", name: "Nhân viên kho" },
  { code: "sales", name: "Bán hàng và CSKH" },
];
const activity = [
  { id: "a2", at: "2026-12-22T10:20:00Z", actorName: "Đức", action: "staff_unlocked" },
  { id: "a1", at: "2026-12-22T09:20:00Z", actorName: "Đức", action: "staff_locked" },
];
const ok = (data: unknown) => ({ data, response: new Response() });
const failed = (status: number) => ({ response: new Response(null, { status }) });

const get = vi.fn<(path: string, init?: unknown) => Promise<unknown>>();
let staffResult: unknown;
let auditResult: unknown;
let rolesResult: unknown;
beforeEach(() => {
  staffResult = ok(staff);
  auditResult = ok({ items: activity, total: 2, pageSize: 20 });
  rolesResult = ok({ items: roles });
  get.mockImplementation(async (path) => (path === "/api/audit" ? auditResult : path === "/api/roles" ? rolesResult : staffResult));
  state.get = get;
});
afterEach(() => {
  cleanup();
  get.mockReset();
  leaf.mockReset();
});

const read = "identity.staff.read";
const audit = "identity.audit.read";
const manage = "identity.staff.manage";
const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });
const page = () => StaffDetailPage({ params: Promise.resolve({ id: "id-anh" }) });
const staffCall = ["/api/staff/{id}", { params: { path: { id: "id-anh" } } }];
const leaf = vi.fn();
const view = async () => render(<PageLeafContext.Provider value={leaf}>{await page()}</PageLeafContext.Provider>);

test("chưa đăng nhập thì về /login và không đọc gì", async () => {
  state.session = { state: "anonymous" };
  await expect(page()).rejects.toThrow("redirect /login");
  expect(get).not.toHaveBeenCalled();
});

test("thiếu identity.staff.read: báo thiếu quyền, không đọc gì", async () => {
  state.session = signedIn([audit]);
  await view();
  expect(screen.getByRole("heading", { name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(leaf).not.toHaveBeenCalled();
  expect(get).not.toHaveBeenCalled();
});

test("có identity.audit.read: đọc nhân viên và nhật ký theo subjectId", async () => {
  state.session = signedIn([read, audit]);
  await view();
  expect(leaf.mock.calls).toEqual([["Đỗ Ánh"]]);
  expect(get.mock.calls).toEqual([staffCall, ["/api/audit", { params: { query: { subjectId: "id-anh" } } }]]);
  expect(screen.getByRole("heading", { level: 1, name: "Đỗ Ánh" })).toBeTruthy();
  expect(screen.getByText("Mở khóa tài khoản")).toBeTruthy();
  expect(screen.getByText("Khóa tài khoản")).toBeTruthy();
});

test("thiếu identity.audit.read: không đọc nhật ký, ẩn khối", async () => {
  state.session = signedIn([read]);
  render(await page());
  expect(get.mock.calls).toEqual([staffCall]);
  expect(screen.queryByText("Hoạt động gần đây")).toBeNull();
});

test.each([404, 400])("id lạ (%i): Không tìm thấy nhân viên, không đọc nhật ký", async (status) => {
  state.session = signedIn([read, audit]);
  staffResult = failed(status);
  await view();
  expect(screen.getByRole("heading", { name: "Không tìm thấy nhân viên" })).toBeTruthy();
  expect(leaf).not.toHaveBeenCalled();
  expect(get.mock.calls).toEqual([staffCall]);
});

test("BFF lỗi khi đọc nhân viên: ném lỗi", async () => {
  state.session = signedIn([read, audit]);
  staffResult = failed(503);
  await expect(page()).rejects.toThrow("bff-admin trả 503");
  expect(get.mock.calls).toEqual([staffCall]);
});

test("BFF lỗi khi đọc nhật ký: ném lỗi", async () => {
  state.session = signedIn([read, audit]);
  auditResult = failed(502);
  await expect(page()).rejects.toThrow("bff-admin trả 502");
});

test("có identity.staff.manage: hiện thao tác tài khoản; thiếu thì ẩn", async () => {
  state.session = signedIn([read, audit, manage]);
  render(<StepUpProvider>{await page()}</StepUpProvider>);
  expect(screen.getByRole("button", { name: "Khóa tài khoản" })).toBeTruthy();
  cleanup();
  state.session = signedIn([read, audit]);
  render(<StepUpProvider>{await page()}</StepUpProvider>);
  expect(screen.queryByRole("button", { name: "Khóa tài khoản" })).toBeNull();
});

test("Sửa phân công: cần cả identity.assignment.manage và identity.role.read; có thì đọc vai trò để chọn", async () => {
  state.session = signedIn([read, audit, "identity.assignment.manage", "identity.role.read"]);
  render(<StepUpProvider>{await page()}</StepUpProvider>);
  // Hai lời gọi chạy song song nên so danh sách đã sắp xếp, không so thứ tự.
  expect(get.mock.calls.map(([path]) => path).sort()).toEqual(["/api/audit", "/api/roles", "/api/staff/{id}"]);
  expect(screen.getByRole("button", { name: "Sửa" })).toBeTruthy();
});

test.each([["identity.assignment.manage"], ["identity.role.read"]])("chỉ có %s: ẩn Sửa, không đọc vai trò", async (only) => {
  state.session = signedIn([read, only]);
  render(<StepUpProvider>{await page()}</StepUpProvider>);
  expect(get.mock.calls.map(([path]) => path)).toEqual(["/api/staff/{id}"]);
  expect(screen.queryByRole("button", { name: "Sửa" })).toBeNull();
});

test("đọc vai trò lỗi: ném lỗi", async () => {
  state.session = signedIn([read, "identity.assignment.manage", "identity.role.read"]);
  rolesResult = failed(503);
  await expect(page()).rejects.toThrow("bff-admin trả 503");
});
