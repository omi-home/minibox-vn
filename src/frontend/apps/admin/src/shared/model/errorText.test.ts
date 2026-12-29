import { expect, test } from "vitest";
import { errorText } from "./errorText";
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
  "idempotency_in_progress",
  "idempotency_key_reused",
  "idempotency_result_withheld",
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

test("mã đã biết trả câu tiếng Việt tương ứng trong messages.errors", () => {
  for (const code of KNOWN_CODES) {
    expect(messages.errors[code], code).toBeTypeOf("string");
    expect(errorText({ code }), code).toBe(messages.errors[code]);
    expect(errorText({ type: `urn:minibox:error:${code}`, title: "Lỗi", status: 400, code }), code).toBe(
      messages.errors[code],
    );
  }
});

test("idempotency_result_withheld nói thao tác đã làm và chỉ cách cấp lại link", () => {
  expect(errorText({ code: "idempotency_result_withheld" })).toBe(
    "Thao tác đã được thực hiện. Nếu chưa nhận được link kích hoạt, hãy mở nhân viên này và bấm Cấp lại link.",
  );
});

test("idempotency_in_progress bảo chờ rồi thử lại", () => {
  expect(errorText({ code: "idempotency_in_progress" })).toBe(
    "Thao tác đang được xử lý. Hãy chờ vài giây rồi thử lại.",
  );
});

test("idempotency_key_reused bảo thử lại", () => {
  expect(errorText({ code: "idempotency_key_reused" })).toBe(
    "Yêu cầu không khớp với lần gửi trước. Hãy thử lại.",
  );
});

test("invalid_credentials giữ câu cũ của màn đăng nhập", () => {
  expect(errorText({ code: "invalid_credentials" })).toBe("Email hoặc mật khẩu không đúng.");
});

test("mã dùng chung cho nhiều thao tác giữ câu đúng cho mọi thao tác", () => {
  expect(messages.errors.mfa_code_invalid).toBe("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");
  expect(messages.errors.privilege_exceeded).toBe(
    "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện.",
  );
  expect(messages.errors.conflict).toBe("Dữ liệu đã bị thay đổi. Hãy tải lại trang rồi thử lại.");
  expect(messages.errors.last_owner).toBe(
    "Không thể bỏ chủ shop cuối cùng còn hoạt động. Hãy giao vai trò Chủ shop cho người khác trước.",
  );
  expect(messages.errors.account_state_invalid).toBe(
    "Trạng thái tài khoản không cho phép thao tác này. Hãy tải lại trang rồi thử lại.",
  );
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
  expect(errorText({ code: "toString" })).toBe(UNAVAILABLE);
  expect(errorText({ code: "constructor" })).toBe(UNAVAILABLE);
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
