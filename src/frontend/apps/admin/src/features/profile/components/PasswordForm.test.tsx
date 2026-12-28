import { toast } from "@minibox/ui";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { PasswordForm } from "./PasswordForm";

// Toast là kho chung của thư viện, nên đếm lệnh gọi thay vì đọc DOM.
vi.mock("@minibox/ui", async (importOriginal) => ({ ...(await importOriginal<typeof import("@minibox/ui")>()), toast: vi.fn() }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  vi.mocked(toast).mockReset();
});

const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const current = () => screen.getByLabelText(/Mật khẩu hiện tại/) as HTMLInputElement;
const next = () => screen.getByLabelText(/Mật khẩu mới/) as HTMLInputElement;
const again = () => screen.getByLabelText(/Nhập lại mật khẩu mới/) as HTMLInputElement;
const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const fill = (cur = "mat-khau-cu-1", a = "mat-khau-moi-1", b = a) => {
  type(current(), cur);
  type(next(), a);
  type(again(), b);
};
const submit = () => fireEvent.click(screen.getByRole("button", { name: "Đổi mật khẩu" }));

test("ô mật khẩu có autocomplete đúng: mật khẩu hiện tại là current-password, hai ô mới là new-password", () => {
  render(<PasswordForm />);
  expect(current().getAttribute("autocomplete")).toBe("current-password");
  expect(next().getAttribute("autocomplete")).toBe("new-password");
  expect(again().getAttribute("autocomplete")).toBe("new-password");
});

test("hai mật khẩu mới khác nhau: lỗi ở ô nhập lại, không gửi", async () => {
  render(<PasswordForm />);
  fill("mat-khau-cu-1", "mat-khau-moi-1", "mat-khau-moi-2");
  submit();
  const msg = await screen.findByText("Hai mật khẩu chưa giống nhau.");
  expect(again().getAttribute("aria-describedby")).toContain(msg.id);
  expect(fetchMock).not.toHaveBeenCalled();
});

test("current_password_invalid: lỗi ở ô mật khẩu hiện tại, không báo toast", async () => {
  fetchMock.mockResolvedValueOnce(problem(400, "current_password_invalid"));
  render(<PasswordForm />);
  fill();
  submit();
  const msg = await screen.findByText("Mật khẩu hiện tại không đúng. Hãy kiểm tra lại rồi thử lại.");
  expect(current().getAttribute("aria-describedby")).toContain(msg.id);
  expect(toast).not.toHaveBeenCalled();
});

test.each([
  ["password_too_short", "Mật khẩu quá ngắn. Cần ít nhất 10 ký tự."],
  ["password_too_long", "Mật khẩu quá dài. Hãy chọn mật khẩu ngắn hơn."],
  ["password_too_common", "Mật khẩu này quá phổ biến. Hãy chọn mật khẩu khác."],
])("%s: lỗi ở ô Mật khẩu mới, không báo toast", async (code, message) => {
  fetchMock.mockResolvedValueOnce(problem(400, code));
  render(<PasswordForm />);
  fill("mat-khau-cu-1", "ngan");
  submit();
  const msg = await screen.findByText(message);
  expect(next().getAttribute("aria-describedby")).toContain(msg.id);
  expect(toast).not.toHaveBeenCalled();
});

test("lỗi khác: hiện toast theo mã lỗi, không gắn vào ô nào", async () => {
  fetchMock.mockResolvedValueOnce(problem(400, "invalid_request"));
  render(<PasswordForm />);
  fill();
  submit();
  await waitFor(() => expect(toast).toHaveBeenCalledWith(expect.objectContaining({ tone: "danger", title: "Thông tin gửi lên chưa hợp lệ. Hãy kiểm tra lại rồi thử lại." })));
  expect(current().getAttribute("aria-describedby")).toBeNull();
});

test("mất mạng: toast câu chung, ba ô giữ nguyên dữ liệu", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("offline"));
  render(<PasswordForm />);
  fill("mat-khau-cu-1", "mat-khau-moi-1", "mat-khau-moi-1");
  submit();
  await waitFor(() => expect(toast).toHaveBeenCalledWith(expect.objectContaining({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." })));
  expect(current().value).toBe("mat-khau-cu-1");
  expect(next().value).toBe("mat-khau-moi-1");
  expect(again().value).toBe("mat-khau-moi-1");
});

test("502 không có thân: toast lỗi chung, ba ô giữ nguyên, không báo thành công", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 502, headers: { "Content-Length": "0" } }));
  render(<PasswordForm />);
  fill("mat-khau-cu-1", "mat-khau-moi-1", "mat-khau-moi-1");
  submit();
  await waitFor(() => expect(toast).toHaveBeenCalledWith(expect.objectContaining({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." })));
  expect(toast).toHaveBeenCalledTimes(1);
  expect(current().value).toBe("mat-khau-cu-1");
  expect(next().value).toBe("mat-khau-moi-1");
  expect(again().value).toBe("mat-khau-moi-1");
});

test("thành công: gửi đúng body tới /api/me/password, xóa form và báo toast", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<PasswordForm />);
  fill("mat-khau-cu-1", "mat-khau-moi-Ánh-1");
  submit();
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã đổi mật khẩu", description: "Các thiết bị khác đã bị đăng xuất." }));
  const request = fetchMock.mock.calls[0]![0] as Request;
  expect(request.method).toBe("POST");
  expect(new URL(request.url).pathname).toBe("/api/me/password");
  expect(await request.json()).toEqual({ currentPassword: "mat-khau-cu-1", newPassword: "mat-khau-moi-Ánh-1" });
  expect(current().value).toBe("");
  expect(next().value).toBe("");
  expect(again().value).toBe("");
});

test("lỗi thì giữ nguyên form, không xóa ô nhập", async () => {
  fetchMock.mockResolvedValueOnce(problem(400, "current_password_invalid"));
  render(<PasswordForm />);
  fill("mat-khau-cu-1");
  submit();
  await screen.findByText("Mật khẩu hiện tại không đúng. Hãy kiểm tra lại rồi thử lại.");
  expect(current().value).toBe("mat-khau-cu-1");
  expect(next().value).toBe("mat-khau-moi-1");
});
