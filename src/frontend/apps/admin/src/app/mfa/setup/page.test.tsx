import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { messages } from "@/shared/model/messages";
import MfaSetupPage from "./page";

vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => undefined }) }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: vi.fn() }) }));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("hiện tiêu đề bật hai lớp và gọi enroll đúng một lần", async () => {
  const fetchMock = vi.fn<typeof fetch>(async () =>
    Response.json({ secret: "JBSWY3DPEHPK3PXP", otpauthUri: "otpauth://totp/Minibox:anh?secret=JBSWY3DPEHPK3PXP" }),
  );
  vi.stubGlobal("fetch", fetchMock);
  render(await MfaSetupPage());
  expect(screen.getByRole("heading", { level: 1, name: messages.auth.setupTitle })).toBeTruthy();
  await screen.findByRole("img", { name: messages.auth.setupQrTitle });
  expect(fetchMock.mock.calls.map(([input]) => `${(input as Request).method} ${new URL((input as Request).url).pathname}`)).toEqual([
    "POST /api/auth/mfa/enroll",
  ]);
});
