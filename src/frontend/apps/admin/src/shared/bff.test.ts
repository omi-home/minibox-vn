// @vitest-environment node
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { getSession, type Session, type SessionUser } from "./bff";

vi.mock("next/headers", () => ({ headers: async () => new Headers({ cookie: "__Host-minibox_admin=old", origin: "https://admin.minibox.test" }) }));

const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubEnv("BFF_ADMIN_URL", "http://bff-admin:8080");
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
});

/** Người dùng trong test: tên có dấu và quyền, vai trò bị giới hạn phạm vi (không chỉ chủ shop toàn hệ thống). */
const anhUser: SessionUser = {
  id: "usr-1",
  email: "anh@minibox.test",
  displayName: "Ánh Nguyễn",
  kind: "staff",
  permissions: ["identity.staff.read"],
  roles: [
    { code: "warehouse", name: "Nhân viên kho", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
    { code: "production", name: "Điều phối sản xuất", farms: ["farm-01"], warehouses: [] },
  ],
  mfaEnabled: true,
};

test("getSession trả phiên khi BFF trả 200 và chuyển tiếp Cookie, Origin", async () => {
  const session: Session = { state: "signed_in", user: anhUser };
  fetchMock.mockResolvedValueOnce(Response.json(session));
  await expect(getSession()).resolves.toEqual(session);
  const [request, init] = fetchMock.mock.calls[0]!;
  expect((request as Request).url).toBe("http://bff-admin:8080/api/session");
  const sent = new Headers(init?.headers);
  expect(sent.get("cookie")).toBe("__Host-minibox_admin=old");
  expect(sent.get("origin")).toBe("https://admin.minibox.test");
});

test("getSession trả mfa_required và mfa_setup_required không kèm user; anonymous không kèm user", async () => {
  const needMfa: Session = { state: "mfa_required" };
  const needSetup: Session = { state: "mfa_setup_required" };
  const anon: Session = { state: "anonymous" };
  fetchMock.mockResolvedValueOnce(Response.json(needMfa));
  await expect(getSession()).resolves.toEqual(needMfa);
  fetchMock.mockResolvedValueOnce(Response.json(needSetup));
  await expect(getSession()).resolves.toEqual(needSetup);
  fetchMock.mockResolvedValueOnce(Response.json(anon));
  await expect(getSession()).resolves.toEqual(anon);
});

test("SessionUser mang đủ quyền và vai trò bị giới hạn phạm vi, kể cả nội dung", async () => {
  const session: Session = { state: "signed_in", user: anhUser };
  fetchMock.mockResolvedValueOnce(Response.json(session));
  await expect(getSession()).resolves.toEqual({
    state: "signed_in",
    user: {
      id: "usr-1",
      email: "anh@minibox.test",
      displayName: "Ánh Nguyễn",
      kind: "staff",
      permissions: ["identity.staff.read"],
      roles: [
        { code: "warehouse", name: "Nhân viên kho", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
        { code: "production", name: "Điều phối sản xuất", farms: ["farm-01"], warehouses: [] },
      ],
      mfaEnabled: true,
    },
  });
});

test("getSession lỗi khi BFF trả 503", async () => {
  fetchMock.mockResolvedValueOnce(Response.json({ code: "service_unavailable" }, { status: 503 }));
  await expect(getSession()).rejects.toThrow();
});

test("getSession lỗi khi lỗi mạng", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  await expect(getSession()).rejects.toThrow();
});
