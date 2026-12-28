import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MfaForm } from "./MfaForm";

const router = { replace: vi.fn(), refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  router.replace.mockReset();
  router.refresh.mockReset();
});

const problem = (status: number, code: string, headers?: Record<string, string>) =>
  Response.json({ code }, { status, headers: { "content-type": "application/problem+json", ...headers } });

const fillAndSubmit = async (code = "123456") => {
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: code } });
  fireEvent.click(screen.getByRole("button", { name: "Xác minh" }));
};

/** Lấy URL và thân JSON của lần gọi fetch đầu; client gọi bằng `Request` object. */
const firstCall = async () => {
  const req = fetchMock.mock.calls[0]![0] as Request;
  return { url: new URL(req.url).pathname, method: req.method, body: await req.clone().json() };
};

test("gửi đúng { code } rồi về / khi xác minh đạt", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<MfaForm />);
  await fillAndSubmit();
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
  expect(await firstCall()).toEqual({ url: "/api/auth/mfa/verify", method: "POST", body: { code: "123456" } });
});

test("mfa_code_invalid: hiện lỗi dưới ô, ô bị xóa, không chuyển trang", async () => {
  fetchMock.mockResolvedValueOnce(problem(400, "mfa_code_invalid"));
  render(<MfaForm />);
  await fillAndSubmit("000000");
  const err = await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");
  const input = screen.getByLabelText(/Mã xác thực/) as HTMLInputElement;
  expect(input.getAttribute("aria-describedby")).toContain(err.id);
  expect(input.value).toBe("");
  expect(document.activeElement).toBe(input);
  expect(router.replace).not.toHaveBeenCalled();
});

test("429 kèm Retry-After: hiện câu chờ tính từ thời gian chờ", async () => {
  fetchMock.mockResolvedValueOnce(problem(429, "too_many_attempts", { "Retry-After": "61" }));
  render(<MfaForm />);
  await fillAndSubmit();
  expect(await screen.findByText("Bạn đã nhập sai nhiều lần. Thử lại sau 2 phút.")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
});

test("thân lỗi không phải JSON: hiện câu hệ thống gián đoạn", async () => {
  fetchMock.mockResolvedValueOnce(new Response("<html>not json</html>", {
    status: 500,
    headers: { "content-type": "text/html" },
  }));
  render(<MfaForm />);
  await fillAndSubmit();
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
});

test("mã khôi phục sai cũng hiện lỗi dưới ô khôi phục và không chuyển trang", async () => {
  fetchMock.mockResolvedValueOnce(problem(400, "mfa_code_invalid"));
  render(<MfaForm />);
  fireEvent.click(screen.getByRole("button", { name: "Dùng mã khôi phục" }));
  fireEvent.change(screen.getByLabelText(/Mã khôi phục/), { target: { value: "7KQ2-M9XD" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác minh" }));
  const err = await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");
  const input = screen.getByLabelText(/Mã khôi phục/) as HTMLInputElement;
  expect(input.getAttribute("aria-describedby")).toContain(err.id);
  expect(input.value).toBe("");
  expect(await firstCall()).toEqual({ url: "/api/auth/mfa/verify", method: "POST", body: { code: "7KQ2-M9XD" } });
  expect(router.replace).not.toHaveBeenCalled();
});

test("mất mạng khi xác minh: hiện câu hệ thống gián đoạn, không chuyển trang", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("offline"));
  render(<MfaForm />);
  await fillAndSubmit();
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
});
