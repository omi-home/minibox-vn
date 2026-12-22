// @vitest-environment node
import { NextRequest } from "next/server";
import { expect, test } from "vitest";
import { proxy } from "@/proxy";
import { securityHeaders } from "./security";

test("header có CSP nonce, HSTS, frame-ancestors, noindex, no-referrer", () => {
  const h = securityHeaders("abc123", false);
  const csp = h["Content-Security-Policy"]!;
  expect(csp).toContain("script-src 'self' 'nonce-abc123' 'strict-dynamic'");
  expect(csp.split("; ").find((d) => d.startsWith("script-src"))).not.toContain("unsafe-inline");
  expect(csp).toContain("frame-ancestors 'none'");
  expect(csp).toContain("object-src 'none'");
  expect(csp).toContain("base-uri 'none'");
  expect(csp).not.toContain("unsafe-eval");
  expect(h["Strict-Transport-Security"]).toMatch(/^max-age=\d{8,}; includeSubDomains$/);
  expect(h["X-Robots-Tag"]).toBe("noindex, nofollow");
  expect(h["Referrer-Policy"]).toBe("no-referrer");
});

test("chế độ dev cho phép unsafe-eval", () => {
  expect(securityHeaders("n", true)["Content-Security-Policy"]).toContain("'unsafe-eval'");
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
