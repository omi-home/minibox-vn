import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ActivateForm } from "./ActivateForm";

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
  window.history.replaceState(null, "", "/activate#token=tok-123");
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  router.replace.mockReset();
});

const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const fill = (a = "mat-khau-moi-1", b = a) => {
  fireEvent.change(screen.getByLabelText(/Mật khẩu mới/), { target: { value: a } });
  fireEvent.change(screen.getByLabelText(/Nhập lại mật khẩu/), { target: { value: b } });
};
const submit = () => fireEvent.click(screen.getByRole("button", { name: "Đặt mật khẩu" }));

test("đọc token từ hash, xóa khỏi thanh địa chỉ, gửi rồi sang đăng nhập", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  expect(window.location.hash).toBe("");
  fill();
  submit();
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login?activated=1"));
  const [url, init] = fetchMock.mock.calls[0]!;
  expect(url).toBe("/api/auth/activate");
  expect(JSON.parse(init?.body as string)).toEqual({ token: "tok-123", password: "mat-khau-moi-1" });
});

test("không có token thì hiện cảnh báo thay form", async () => {
  window.history.replaceState(null, "", "/activate");
  render(<ActivateForm />);
  expect(await screen.findByText("Link không còn hiệu lực")).toBeTruthy();
  expect(screen.getByText("Hãy xin cấp link mới.")).toBeTruthy();
  expect(screen.queryByLabelText(/Mật khẩu mới/)).toBeNull();
});

test("activation_link_invalid thì hiện cảnh báo thay form", async () => {
  fetchMock.mockResolvedValueOnce(problem(410, "activation_link_invalid"));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  expect(await screen.findByText("Link không còn hiệu lực")).toBeTruthy();
  expect(screen.queryByLabelText(/Mật khẩu mới/)).toBeNull();
});

test("hai mật khẩu khác nhau thì báo lỗi và không gửi", async () => {
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill("mat-khau-moi-1", "mat-khau-moi-2");
  submit();
  expect(await screen.findByText("Hai mật khẩu chưa giống nhau.")).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
});

test.each([
  ["password_too_short", "Mật khẩu quá ngắn. Cần ít nhất 10 ký tự."],
  ["password_too_long", "Mật khẩu quá dài. Hãy chọn mật khẩu ngắn hơn."],
  ["password_too_common", "Mật khẩu này quá phổ biến. Hãy chọn mật khẩu khác."],
])("%s hiện câu riêng dưới ô Mật khẩu mới", async (code, text) => {
  fetchMock.mockResolvedValueOnce(problem(400, code));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  const msg = await screen.findByText(text);
  expect(screen.getByLabelText(/Mật khẩu mới/).getAttribute("aria-describedby")).toContain(msg.id);
  expect(router.replace).not.toHaveBeenCalled();
});

test("503 hiện thông báo gián đoạn", async () => {
  fetchMock.mockResolvedValueOnce(problem(503, "service_unavailable"));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
});

test("lỗi mạng hiện thông báo gián đoạn và cho gửi lại", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("network"));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  submit();
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login?activated=1"));
});

test("StrictMode không làm mất token", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(
    <StrictMode>
      <ActivateForm />
    </StrictMode>,
  );
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  await waitFor(() => expect(router.replace).toHaveBeenCalled());
  expect(JSON.parse(fetchMock.mock.calls[0]![1]?.body as string).token).toBe("tok-123");
});

test("link không hiệu lực rồi mở link mới cùng tab: form trở lại và gửi token mới", async () => {
  fetchMock.mockResolvedValueOnce(problem(410, "activation_link_invalid")).mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  fill();
  submit();
  await screen.findByText("Link không còn hiệu lực");
  act(() => {
    window.history.replaceState(null, "", "/activate#token=tok-new");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await screen.findByLabelText(/Mật khẩu mới/);
  expect(screen.queryByText("Link không còn hiệu lực")).toBeNull();
  expect(window.location.hash).toBe("");
  fill();
  submit();
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login?activated=1"));
  expect(JSON.parse(fetchMock.mock.calls[1]![1]?.body as string).token).toBe("tok-new");
});

test("hash bị xóa không bị coi là không có token", async () => {
  render(<ActivateForm />);
  await screen.findByLabelText(/Mật khẩu mới/);
  act(() => {
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(screen.getByLabelText(/Mật khẩu mới/)).toBeTruthy();
});
