import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { CopyButton } from "./CopyButton";

const writeText = vi.fn<(text: string) => Promise<void>>();
beforeEach(() => vi.stubGlobal("navigator", { clipboard: { writeText } }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  writeText.mockReset();
});

test("bấm thì chép đúng nội dung và báo Đã chép", async () => {
  writeText.mockResolvedValueOnce(undefined);
  render(<CopyButton text="7KQ2-M9XD" label="Sao chép mã" />);
  fireEvent.click(screen.getByRole("button", { name: "Sao chép mã" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Đã chép" })).toBeTruthy());
  expect(writeText).toHaveBeenCalledWith("7KQ2-M9XD");
});

test("clipboard bị chặn thì báo Hãy chép bằng tay", async () => {
  writeText.mockRejectedValueOnce(new DOMException("denied", "NotAllowedError"));
  render(<CopyButton text="7KQ2-M9XD" label="Sao chép mã" />);
  fireEvent.click(screen.getByRole("button", { name: "Sao chép mã" }));
  expect(await screen.findByRole("button", { name: "Hãy chép bằng tay" })).toBeTruthy();
});

test("sau 2,5 giây kết quả chép trở về nhãn cũ", async () => {
  vi.useFakeTimers();
  try {
    writeText.mockRejectedValueOnce(new DOMException("denied", "NotAllowedError"));
    render(<CopyButton text="7KQ2-M9XD" label="Sao chép mã" />);
    fireEvent.click(screen.getByRole("button", { name: "Sao chép mã" }));
    await act(async () => {});
    expect(screen.getByRole("button", { name: "Hãy chép bằng tay" })).toBeTruthy();
    act(() => vi.advanceTimersByTime(2499));
    expect(screen.getByRole("button", { name: "Hãy chép bằng tay" })).toBeTruthy();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByRole("button", { name: "Sao chép mã" })).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

test("chữ kết quả nằm trong vùng aria-live polite, cho cả đã chép và chép lỗi", async () => {
  writeText.mockResolvedValueOnce(undefined);
  render(<CopyButton text="7KQ2-M9XD" label="Sao chép mã" />);
  const live = () => screen.getByRole("button").querySelector('[aria-live="polite"]');
  expect(live()?.textContent).toBe("Sao chép mã");
  fireEvent.click(screen.getByRole("button"));
  await waitFor(() => expect(live()?.textContent).toBe("Đã chép"));
  writeText.mockRejectedValueOnce(new DOMException("denied", "NotAllowedError"));
  fireEvent.click(screen.getByRole("button"));
  await waitFor(() => expect(live()?.textContent).toBe("Hãy chép bằng tay"));
});

test("mỗi lần bấm tính lại 2,5 giây: bấm lại lúc 2 giây thì còn Đã chép lúc 4 giây", async () => {
  vi.useFakeTimers();
  try {
    writeText.mockResolvedValue(undefined);
    render(<CopyButton text="7KQ2-M9XD" label="Sao chép mã" />);
    const copied = () => screen.getByRole("button", { name: "Đã chép" });
    fireEvent.click(screen.getByRole("button", { name: "Sao chép mã" }));
    await act(async () => {});
    expect(copied()).toBeTruthy();
    act(() => vi.advanceTimersByTime(2000));
    fireEvent.click(copied());
    await act(async () => {});
    act(() => vi.advanceTimersByTime(2000));
    expect(copied()).toBeTruthy();
    act(() => vi.advanceTimersByTime(499));
    expect(copied()).toBeTruthy();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByRole("button", { name: "Sao chép mã" })).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});
