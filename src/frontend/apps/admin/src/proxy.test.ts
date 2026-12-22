// @vitest-environment node
import { NextRequest } from "next/server";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { config, proxy, sessionCookieOf } from "./proxy";

const ORIGIN = "https://admin.minibox.test";
const BFF = "http://bff-admin:8080";
const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubEnv("BFF_ADMIN_URL", BFF);
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
});

const page = (path: string, init: ConstructorParameters<typeof NextRequest>[1] = { headers: { cookie: "__Host-minibox_admin=old" } }) => new NextRequest(ORIGIN + path, init);
const session = (state: "anonymous" | "signed_in", setCookie?: string) =>
  new Response(JSON.stringify({ state }), { headers: { "content-type": "application/json", ...(setCookie ? { "set-cookie": setCookie } : {}) } });
const location = (response: Response) => response.headers.get("location")?.replace(ORIGIN, "") ?? null;
const go = async (path: string, response: Response) => {
  fetchMock.mockResolvedValueOnce(response);
  return location(await proxy(page(path)));
};

test("chưa đăng nhập vào / hoặc trang khác thì về /login, vào /login được", async () => {
  expect(await go("/", session("anonymous"))).toBe("/login");
  expect(await go("/orders", session("anonymous"))).toBe("/login");
  expect(await go("/login", session("anonymous"))).toBeNull();
});

test("đã đăng nhập vào /login thì về /, vào / được", async () => {
  expect(await go("/login", session("signed_in"))).toBe("/");
  expect(await go("/", session("signed_in"))).toBeNull();
  const [url, init] = fetchMock.mock.calls[0]!;
  expect(String(url)).toBe(`${BFF}/api/session`);
  expect(new Headers(init?.headers).get("cookie")).toBe("__Host-minibox_admin=old");
});

test("/activate luôn vào được dù đã đăng nhập hay chưa", async () => {
  expect(await go("/activate", session("anonymous"))).toBeNull();
  expect(await go("/activate", session("signed_in"))).toBeNull();
});

test("BFF lỗi mạng hoặc 5xx thì không chuyển về /login", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  expect(location(await proxy(page("/")))).toBeNull();
  fetchMock.mockResolvedValueOnce(Response.json({ code: "service_unavailable" }, { status: 503 }));
  expect(location(await proxy(page("/")))).toBeNull();
  expect(await go("/", Response.json({ code: "x" }, { status: 401 }))).toBeNull();
});

test("BFF xoay cookie: chuyển cho trình duyệt và cho Server Component của chính request", async () => {
  fetchMock.mockResolvedValueOnce(session("signed_in", "__Host-minibox_admin=new; Path=/; HttpOnly; Secure; SameSite=Lax"));
  const response = await proxy(page("/"));
  expect(response.headers.get("set-cookie")).toContain("__Host-minibox_admin=new");
  expect(response.headers.get("x-middleware-request-cookie")).toContain("__Host-minibox_admin=new");
});

test("BFF lỗi 503 kèm cookie mới: giữ cookie, không chuyển trang; không có cookie thì để yên", async () => {
  fetchMock.mockResolvedValueOnce(Response.json({ code: "service_unavailable" }, { status: 503, headers: { "set-cookie": "__Host-minibox_admin=new; Path=/; HttpOnly; Secure" } }));
  const response = await proxy(page("/"));
  expect(location(response)).toBeNull();
  expect(response.headers.get("set-cookie")).toContain("__Host-minibox_admin=new");
  expect(response.headers.get("x-middleware-request-cookie")).toContain("__Host-minibox_admin=new");
  fetchMock.mockResolvedValueOnce(Response.json({ code: "service_unavailable" }, { status: 503 }));
  const plain = await proxy(page("/"));
  expect(location(plain)).toBeNull();
  expect(plain.headers.get("set-cookie")).toBeNull();
});

test("/api/* chuyển thẳng tới BFF, giữ Origin và Cookie, không hỏi phiên", async () => {
  const request = page("/api/auth/login?x=1", { method: "POST", headers: { origin: ORIGIN, cookie: "__Host-minibox_admin=old" } });
  const response = await proxy(request);
  expect(response.headers.get("x-middleware-rewrite")).toBe(`${BFF}/api/auth/login?x=1`);
  expect(request.headers.get("origin")).toBe(ORIGIN);
  expect(request.headers.get("cookie")).toBe("__Host-minibox_admin=old");
  expect(fetchMock).not.toHaveBeenCalled();
});

test("sessionCookieOf đọc cookie phiên mới, nhận ra cookie bị xoá, bỏ qua cookie khác", () => {
  expect(sessionCookieOf(["a=1", "__Host-minibox_admin=v.x=; Path=/"])).toBe("v.x=");
  expect(sessionCookieOf(["__Host-minibox_admin=; Path=/; Max-Age=0"])).toBe("");
  expect(sessionCookieOf(["other=1"])).toBeUndefined();
});

test("proxy gắn header với nonce mới mỗi request và chuyển nonce cho Next render", async () => {
  const csp = async () => {
    const res = await proxy(new NextRequest("https://admin.minibox.test/login"));
    const value = res.headers.get("content-security-policy") ?? "";
    expect(res.headers.get("x-middleware-request-content-security-policy")).toBe(value);
    expect(res.headers.get("x-robots-tag")).toBe("noindex, nofollow");
    return /'nonce-([A-Za-z0-9+/=]+)'/.exec(value)?.[1];
  };
  const [a, b] = [await csp(), await csp()];
  expect(a).toBeTruthy();
  expect(a).not.toBe(b);
});

test("BFF treo quá 3 giây thì không chuyển về /login", async () => {
  const timeout = vi.spyOn(AbortSignal, "timeout").mockReturnValue(AbortSignal.timeout(10));
  fetchMock.mockImplementationOnce(
    (_url, init) => new Promise((_resolve, reject) => init?.signal?.addEventListener("abort", () => reject(init.signal?.reason))),
  );
  expect(location(await proxy(page("/")))).toBeNull();
  expect(timeout).toHaveBeenCalledWith(3000);
  timeout.mockRestore();
});

test("/robots.txt không qua proxy nên không bị chuyển về /login", () => {
  const matcher = new RegExp(`^${config.matcher[0]}$`);
  expect(matcher.test("/robots.txt")).toBe(false);
  expect(matcher.test("/")).toBe(true);
});
