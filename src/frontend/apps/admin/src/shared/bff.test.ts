// @vitest-environment node
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { getSession } from "./bff";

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

test("getSession trả phiên khi BFF trả 200 và chuyển tiếp Cookie, Origin", async () => {
  const session = { state: "signed_in", user: { id: "1", email: "a@b.c", displayName: "A", kind: "staff" } };
  fetchMock.mockResolvedValueOnce(Response.json(session));
  await expect(getSession()).resolves.toEqual(session);
  const [request, init] = fetchMock.mock.calls[0]!;
  expect((request as Request).url).toBe("http://bff-admin:8080/api/session");
  const sent = new Headers(init?.headers);
  expect(sent.get("cookie")).toBe("__Host-minibox_admin=old");
  expect(sent.get("origin")).toBe("https://admin.minibox.test");
});

test("getSession lỗi khi BFF trả 503", async () => {
  fetchMock.mockResolvedValueOnce(Response.json({ code: "service_unavailable" }, { status: 503 }));
  await expect(getSession()).rejects.toThrow();
});

test("getSession lỗi khi lỗi mạng", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  await expect(getSession()).rejects.toThrow();
});
