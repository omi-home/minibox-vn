import { afterEach, expect, test, vi } from "vitest";
import { api, errorText } from "./api";
import { messages } from "./messages";

/** Câu chung khi không đọc được mã lỗi hoặc mã lỗi không có câu riêng. */
const UNAVAILABLE = "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.";

/** Mã lỗi có câu riêng trong `messages.errors`, trừ `too_many_attempts` là hàm theo số phút chờ. */
const KNOWN_CODES = [
  "account_state_invalid",
  "activation_link_invalid",
  "assignment_invalid",
  "conflict",
  "current_password_invalid",
  "display_name_invalid",
  "email_invalid",
  "email_taken",
  "forbidden",
  "invalid_credentials",
  "invalid_request",
  "last_owner",
  "mfa_already_enabled",
  "mfa_code_invalid",
  "mfa_not_enabled",
  "mfa_required",
  "not_found",
  "origin_rejected",
  "password_too_common",
  "password_too_long",
  "password_too_short",
  "permission_unknown",
  "privilege_exceeded",
  "request_too_large",
  "role_immutable",
  "session_expired",
  "step_up_required",
  "unauthorized",
] as const;

/** Mã lỗi dùng câu chung vì chỉ có một cách xử lý là chờ rồi thử lại. */
const GENERIC_CODES = ["auth_unavailable", "internal_error", "service_unavailable"] as const;

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  vi.unstubAllGlobals();
  fetchMock.mockReset();
});

test("api() gọi cùng origin với trang admin", async () => {
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  const { response } = await api().POST("/api/auth/login", {
    body: { identifier: "anh@minibox.vn", password: "mat-khau-du-dai-123" },
  });
  expect(response.status).toBe(204);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  const [request] = fetchMock.mock.calls[0]!;
  expect((request as Request).url).toBe(`${window.location.origin}/api/auth/login`);
  expect((request as Request).method).toBe("POST");
});

test("mã đã biết trả câu tiếng Việt tương ứng trong messages.errors", () => {
  for (const code of KNOWN_CODES) {
    expect(messages.errors[code], code).toBeTypeOf("string");
    expect(errorText({ code }), code).toBe(messages.errors[code]);
    expect(errorText({ type: `urn:minibox:error:${code}`, title: "Lỗi", status: 400, code }), code).toBe(
      messages.errors[code],
    );
  }
});

test("invalid_credentials giữ câu cũ của màn đăng nhập", () => {
  expect(errorText({ code: "invalid_credentials" })).toBe("Email hoặc mật khẩu không đúng.");
});

test("mọi mã lỗi mới của plan đều có câu riêng và không dùng gạch dài", () => {
  expect(Object.keys(messages.errors).sort()).toEqual([...KNOWN_CODES, "too_many_attempts"].sort());
  for (const value of Object.values(messages.errors)) {
    const text = typeof value === "function" ? value(2) : value;
    expect(text).not.toContain("—");
    expect(text.length).toBeGreaterThan(0);
  }
});

test("too_many_attempts với Retry-After 61 trả câu chờ 2 phút", () => {
  const response = new Response(null, { headers: { "Retry-After": "61" } });
  expect(errorText({ code: "too_many_attempts" }, response)).toBe(
    "Bạn đã nhập sai nhiều lần. Thử lại sau 2 phút.",
  );
});

test("too_many_attempts làm tròn phút chờ lên; thiếu header thì chờ ít phút", () => {
  expect(
    errorText({ code: "too_many_attempts" }, new Response(null, { headers: { "Retry-After": "60" } })),
  ).toBe("Bạn đã nhập sai nhiều lần. Thử lại sau 1 phút.");
  expect(
    errorText({ code: "too_many_attempts" }, new Response(null, { headers: { "Retry-After": "30" } })),
  ).toBe("Bạn đã nhập sai nhiều lần. Thử lại sau 1 phút.");
  expect(errorText({ code: "too_many_attempts" })).toBe("Bạn đã nhập sai nhiều lần. Thử lại sau ít phút.");
  expect(
    errorText({ code: "too_many_attempts" }, new Response(null, { headers: { "Retry-After": "abc" } })),
  ).toBe("Bạn đã nhập sai nhiều lần. Thử lại sau ít phút.");
  expect(
    errorText({ code: "too_many_attempts" }, new Response(null, { headers: { "Retry-After": "0" } })),
  ).toBe("Bạn đã nhập sai nhiều lần. Thử lại sau ít phút.");
});

test("mã lạ trả câu hệ thống tạm thời gián đoạn", () => {
  expect(errorText({ code: "ma_loi_la" })).toBe(UNAVAILABLE);
});

test("mất mạng và giá trị lạ trả câu hệ thống tạm thời gián đoạn", () => {
  expect(errorText(new TypeError("fetch failed"))).toBe(UNAVAILABLE);
  expect(errorText(undefined)).toBe(UNAVAILABLE);
  expect(errorText(null)).toBe(UNAVAILABLE);
  expect(errorText("lỗi mạng")).toBe(UNAVAILABLE);
  expect(errorText({})).toBe(UNAVAILABLE);
  expect(errorText({ code: 429 })).toBe(UNAVAILABLE);
});

test("mã chỉ dùng câu chung trả câu hệ thống tạm thời gián đoạn", () => {
  for (const code of GENERIC_CODES) {
    expect(errorText({ code }), code).toBe(UNAVAILABLE);
  }
});
