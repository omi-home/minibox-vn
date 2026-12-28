import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import AuditPage from "./page";

const state = vi.hoisted(() => ({ session: undefined as unknown, results: {} as Record<string, unknown>, get: undefined as unknown as ReturnType<typeof vi.fn> }));
vi.mock("@/shared/api/bff", () => ({ bff: async () => ({ GET: state.get }) }));
vi.mock("@/shared/use-cases/session", () => ({ getSession: async () => state.session }));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn() }),
  redirect: (to: string) => {
    throw new Error(`redirect ${to}`);
  },
}));

const actorId = "22222222-2222-4222-8222-222222222222";
const items = [
  { id: "a1", at: "2026-12-23T00:44:00Z", actorName: "Đỗ Ánh", action: "login", targetName: "Đỗ Ánh", before: [], after: [] },
  { id: "a2", at: "2026-12-22T00:44:00Z", actorName: "Trần Đức", action: "login", targetName: "Trần Đức", before: [], after: [] },
];
const staff = [
  { id: "11111111-1111-4111-8111-111111111111", displayName: "Đỗ Ánh", email: "anh@minibox.test" },
  { id: actorId, displayName: "Trần Đức", email: "duc@minibox.test" },
];
const signedIn = (permissions: string[]) => ({ state: "signed_in", user: { permissions } });
const open = async (search: Record<string, string | string[]> = {}) => render(await AuditPage({ searchParams: Promise.resolve(search) }));
const auditQuery = () => state.get.mock.calls.find(([path]) => path === "/api/audit")?.[1].params.query;

beforeEach(() => {
  state.session = signedIn(["identity.audit.read", "identity.staff.read"]);
  state.results = {
    "/api/audit": { data: { items, total: 45, pageSize: 20 }, response: { status: 200 } },
    "/api/staff": { data: { items: staff }, response: { status: 200 } },
  };
  state.get = vi.fn(async (path: string) => state.results[path]);
});
afterEach(cleanup);

test("chưa đăng nhập thì về /login, không đọc gì", async () => {
  state.session = { state: "anonymous" };
  await expect(open()).rejects.toThrow("redirect /login");
  expect(state.get).not.toHaveBeenCalled();
});

test("thiếu identity.audit.read: báo thiếu quyền, không đọc gì", async () => {
  state.session = signedIn(["identity.staff.read"]);
  await open();
  expect(screen.getByRole("heading", { level: 1, name: "Bạn không có quyền xem trang này" })).toBeTruthy();
  expect(state.get).not.toHaveBeenCalled();
});

test("không có bộ lọc: đọc nhật ký và danh sách người, hiện đủ dòng", async () => {
  await open();
  expect(auditQuery()).toEqual({});
  expect(state.get.mock.calls.map(([path]) => path).sort()).toEqual(["/api/audit", "/api/staff"]);
  const rows = within(screen.getByRole("table", { name: "Nhật ký thao tác" })).getAllByRole("row").slice(1);
  expect(rows.map((r) => within(r).getAllByRole("cell")[1]?.textContent)).toEqual(["Đỗ Ánh", "Trần Đức"]);
  expect(screen.getByRole("combobox", { name: "Người thực hiện" })).toBeTruthy();
});

test("mở lại URL ra đúng bộ lọc; ngày kết thúc tính trọn ngày theo giờ Việt Nam", async () => {
  await open({ page: "2", action: "login", actorId, from: "2026-12-01", to: "2026-12-31" });
  expect(auditQuery()).toEqual({ page: 2, action: "login", actorId, from: "2026-12-01T00:00:00+07:00", to: "2027-01-01T00:00:00+07:00" });
  expect(screen.getByRole("combobox", { name: "Người thực hiện" }).textContent).toBe("Trần Đức");
  expect((screen.getByRole("combobox", { name: "Thao tác" }) as HTMLSelectElement).value).toBe("login");
  expect(screen.getByRole("button", { name: "Thời gian" }).textContent).toBe("01/12/2026 → 31/12/2026");
  expect(screen.getByRole("button", { name: "Trang 2" }).getAttribute("aria-current")).toBe("page");
});

test.each<[string, Record<string, string | string[]>]>([
  ["page bằng 0", { page: "0" }],
  ["page không phải số", { page: "2a" }],
  ["page quá lớn", { page: "1000000000" }],
  ["action sai dạng", { action: "Login!" }],
  ["action lặp lại", { action: ["login", "role_changed"] }],
  ["actorId không phải UUID", { actorId: "abc" }],
  ["ngày không có thật", { from: "2026-02-30", to: "2026-03-01" }],
  ["tháng không có thật", { from: "2026-12-01", to: "2026-13-01" }],
  ["ngày sai dạng", { from: "01/12/2026", to: "2026-12-02" }],
  ["ngày chỉ có năm", { from: "2026", to: "2027" }],
  ["chỉ có ngày đầu", { from: "2026-12-01" }],
  ["chỉ có ngày cuối", { to: "2026-12-01" }],
])("URL sửa tay, %s: bỏ tham số đó", async (_, search) => {
  await open(search);
  expect(auditQuery()).toEqual({});
});

test("thiếu identity.staff.read: không đọc danh sách người, ẩn ô lọc người và bỏ actorId", async () => {
  state.session = signedIn(["identity.audit.read"]);
  await open({ actorId });
  expect(state.get.mock.calls.map(([path]) => path)).toEqual(["/api/audit"]);
  expect(auditQuery()).toEqual({});
  expect(screen.queryByRole("combobox", { name: "Người thực hiện" })).toBeNull();
});

test.each(["/api/audit", "/api/staff"])("%s lỗi thì ném lỗi để error.tsx báo", async (path) => {
  state.results[path] = { data: undefined, response: { status: 503 } };
  await expect(open()).rejects.toThrow("bff-admin trả 503");
});
