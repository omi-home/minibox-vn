// @vitest-environment node
import { expect, test } from "vitest";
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
