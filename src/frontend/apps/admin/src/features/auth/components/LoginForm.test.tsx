import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { messages } from "@/shared/model/messages";
import { LoginForm } from "./LoginForm";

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

const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const fill = () => {
  fireEvent.change(screen.getByLabelText(/Email/), { target: { value: "a@minibox.test" } });
  fireEvent.change(screen.getByLabelText(/Mật khẩu/), { target: { value: "mat-khau-dung" } });
};

test("gửi đúng identifier và password rồi vào trang chủ", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<LoginForm />);
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
  const [url, init] = fetchMock.mock.calls[0]!;
  expect(url).toBe("/api/auth/login");
  expect(JSON.parse(init?.body as string)).toEqual({ identifier: "a@minibox.test", password: "mat-khau-dung" });
});

test("bấm hai lần chỉ gửi một request", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  render(<LoginForm />);
  fill();
  const form = screen.getByRole("button", { name: "Đăng nhập" }).closest("form")!;
  fireEvent.submit(form);
  fireEvent.submit(form);
  await waitFor(() => expect(router.replace).toHaveBeenCalled());
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

test("invalid_credentials: lỗi dưới ô mật khẩu, giữ email, xóa mật khẩu, focus về ô mật khẩu", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "invalid_credentials"));
  render(<LoginForm />);
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  expect(await screen.findByText("Email hoặc mật khẩu không đúng.")).toBeTruthy();
  const password = screen.getByLabelText(/Mật khẩu/) as HTMLInputElement;
  expect((screen.getByLabelText(/Email/) as HTMLInputElement).value).toBe("a@minibox.test");
  expect(password.value).toBe("");
  expect(document.activeElement).toBe(password);
  expect(router.replace).not.toHaveBeenCalled();
});

test("503 hiện thông báo gián đoạn", async () => {
  fetchMock.mockResolvedValueOnce(problem(503, "unavailable"));
  render(<LoginForm />);
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
});

test("lỗi mạng hiện thông báo gián đoạn và cho gửi lại", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("network"));
  render(<LoginForm />);
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
});

test("activated hiện dòng báo đã đặt mật khẩu", () => {
  render(<LoginForm activated />);
  const alert = screen.getByText("Đã đặt mật khẩu. Hãy đăng nhập.").closest('[role="status"]');
  expect(alert).toBeTruthy();
  expect(alert?.className).toContain("success");
});

test("429 hiện Alert tạm dừng kèm thời gian chờ và khóa nút gửi cho tới hết thời gian", async () => {
  vi.useFakeTimers();
  try {
    fetchMock.mockResolvedValueOnce(
      Response.json(
        { code: "too_many_attempts" },
        { status: 429, headers: { "content-type": "application/problem+json", "Retry-After": "61" } },
      ),
    );
    render(<LoginForm />);
    fill();
    fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
    await act(async () => {});
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("Tạm dừng đăng nhập");
    expect(alert.textContent).toContain("Thử lại sau 2 phút.");
    const submitButton = screen.getByRole("button", { name: "Đăng nhập" }) as HTMLButtonElement;
    expect(submitButton.disabled).toBe(true);
    expect(router.replace).not.toHaveBeenCalled();

    const form = submitButton.closest("form")!;
    fireEvent.submit(form);
    await act(async () => {});
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(submitButton.disabled).toBe(true);

    act(() => vi.advanceTimersByTime(60_000));
    expect(submitButton.disabled).toBe(true);

    act(() => vi.advanceTimersByTime(1_000));
    expect(submitButton.disabled).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

test("429 không có Retry-After: khóa một phút, câu chờ ít phút, mở lại sau 60 giây", async () => {
  vi.useFakeTimers();
  try {
    fetchMock.mockResolvedValueOnce(problem(429, "too_many_attempts"));
    render(<LoginForm />);
    fill();
    fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
    await act(async () => {});
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("Tạm dừng đăng nhập");
    expect(alert.textContent).toContain("Thử lại sau ít phút.");
    const submitButton = screen.getByRole("button", { name: "Đăng nhập" }) as HTMLButtonElement;
    expect(submitButton.disabled).toBe(true);
    expect(router.replace).not.toHaveBeenCalled();

    act(() => vi.advanceTimersByTime(59_000));
    expect(submitButton.disabled).toBe(true);

    act(() => vi.advanceTimersByTime(1_000));
    expect(submitButton.disabled).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

test.each([
  [401, "account_disabled"],
  [403, "invalid_credentials"],
  [429, "rate_limited"],
  [503, "too_many_attempts"],
])("%i %s hiện thông báo gián đoạn, không khóa nút gửi và không chuyển trang", async (status, code) => {
  fetchMock.mockResolvedValueOnce(problem(status, code));
  render(<LoginForm />);
  fill();
  fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
  expect(await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.")).toBeTruthy();
  expect((screen.getByRole("button", { name: "Đăng nhập" }) as HTMLButtonElement).disabled).toBe(false);
  expect(router.replace).not.toHaveBeenCalled();
});

test.each(["0", "Infinity"])("429 với Retry-After %s không hợp lệ: khóa đúng một phút", async (retryAfter) => {
  vi.useFakeTimers();
  try {
    fetchMock.mockResolvedValueOnce(
      Response.json({ code: "too_many_attempts" }, { status: 429, headers: { "Retry-After": retryAfter } }),
    );
    render(<LoginForm />);
    fill();
    fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));
    await act(async () => {});
    const submitButton = screen.getByRole("button", { name: "Đăng nhập" }) as HTMLButtonElement;
    act(() => vi.advanceTimersByTime(59_000));
    expect(submitButton.disabled).toBe(true);

    act(() => vi.advanceTimersByTime(1_000));
    expect(submitButton.disabled).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

test("câu dẫn và chân panel nhắc bước hai lớp và ghi nhật ký", () => {
  expect(messages.auth.loginDescription).toBe(
    "Dùng tài khoản nhân viên Minibox. Bước sau cần mã xác thực hai lớp.",
  );
  expect(messages.auth.notice).toContain("Mỗi lần đăng nhập và thao tác nhạy cảm đều được ghi nhật ký.");
});
