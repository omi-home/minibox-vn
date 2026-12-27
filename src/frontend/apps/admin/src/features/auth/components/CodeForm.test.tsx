import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { CodeForm } from "./CodeForm";

afterEach(() => {
  cleanup();
});

const renderForm = (overrides: Partial<Parameters<typeof CodeForm>[0]> = {}) => {
  const send = vi.fn(async () => undefined);
  const onDone = vi.fn(() => {});
  render(<CodeForm send={send} onDone={onDone} submitLabel="Xác minh" {...overrides} />);
  return { send, onDone };
};

const submitButton = () => screen.getByRole("button", { name: "Xác minh" });

const fillAndSubmit = (label: RegExp, value: string) => {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
  fireEvent.click(submitButton());
};

test("5 chữ số: báo Mã gồm đúng 6 chữ số. và không gửi", () => {
  const { send } = renderForm();
  fillAndSubmit(/Mã xác thực/, "12345");
  expect(screen.getByText("Mã gồm đúng 6 chữ số.")).toBeTruthy();
  expect(send).not.toHaveBeenCalled();
});

test("123 456 gửi 123456", async () => {
  const { send, onDone } = renderForm();
  fillAndSubmit(/Mã xác thực/, "123 456");
  await waitFor(() => expect(send).toHaveBeenCalledWith("123456"));
  await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
});

test("Dùng mã khôi phục đổi ô nhập", () => {
  renderForm();
  fireEvent.click(screen.getByRole("button", { name: "Dùng mã khôi phục" }));
  expect(screen.getByLabelText(/Mã khôi phục/)).toBeTruthy();
  expect(screen.queryByLabelText(/Mã xác thực/)).toBeNull();
  expect(screen.getByRole("button", { name: "Dùng mã trong ứng dụng" })).toBeTruthy();
});

test("mã sai: lỗi dưới ô, ô được xóa và focus", async () => {
  const send = vi.fn(async () => "Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");
  const onDone = vi.fn(() => {});
  render(<CodeForm send={send} onDone={onDone} submitLabel="Xác minh" />);
  fillAndSubmit(/Mã xác thực/, "000000");
  const err = await screen.findByText("Mã không đúng hoặc đã dùng. Hãy nhập mã khác.");
  const input = screen.getByLabelText(/Mã xác thực/) as HTMLInputElement;
  expect(input.getAttribute("aria-describedby")).toContain(err.id);
  expect(input.value).toBe("");
  expect(document.activeElement).toBe(input);
  expect(onDone).not.toHaveBeenCalled();
});

test("bấm hai lần chỉ gửi một lần, sau khi thành công gửi lần ba vẫn không gọi thêm", async () => {
  let resolveSend!: (v: string | undefined) => void;
  const send = vi.fn(() => new Promise<string | undefined>((res) => { resolveSend = res; }));
  const onDone = vi.fn(() => {});
  render(<CodeForm send={send} onDone={onDone} submitLabel="Xác minh" />);
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  const form = submitButton().closest("form")!;
  fireEvent.submit(form);
  fireEvent.submit(form);
  expect(send).toHaveBeenCalledTimes(1);
  resolveSend(undefined);
  await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
  fireEvent.submit(form);
  expect(send).toHaveBeenCalledTimes(1);
});

test("send bị từ chối (mất mạng): hiện câu gián đoạn dưới ô, không gọi onDone, gửi lại được", async () => {
  const send = vi
    .fn<Parameters<typeof CodeForm>[0]["send"]>()
    .mockRejectedValueOnce(new TypeError("network"))
    .mockResolvedValueOnce(undefined);
  const onDone = vi.fn(() => {});
  render(<CodeForm send={send} onDone={onDone} submitLabel="Xác minh" />);
  fillAndSubmit(/Mã xác thực/, "123456");
  const err = await screen.findByText("Hệ thống tạm thời gián đoạn. Thử lại sau ít phút.");
  const input = screen.getByLabelText(/Mã xác thực/) as HTMLInputElement;
  expect(input.getAttribute("aria-describedby")).toContain(err.id);
  expect(onDone).not.toHaveBeenCalled();
  fillAndSubmit(/Mã xác thực/, "123456");
  await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
  expect(send).toHaveBeenCalledTimes(2);
});

test("nút đổi kiểu mã bị khóa khi đang gửi", async () => {
  let resolveSend!: (v: string | undefined) => void;
  const send = vi.fn(() => new Promise<string | undefined>((res) => { resolveSend = res; }));
  const onDone = vi.fn(() => {});
  render(<CodeForm send={send} onDone={onDone} submitLabel="Xác minh" />);
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  const toggle = screen.getByRole("button", { name: "Dùng mã khôi phục" }) as HTMLButtonElement;
  fireEvent.click(submitButton());
  expect(toggle.disabled).toBe(true);
  resolveSend(undefined);
  await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
});

test("ô có autocomplete one-time-code và maxLength 7", () => {
  renderForm();
  const input = screen.getByLabelText(/Mã xác thực/) as HTMLInputElement;
  expect(input.getAttribute("autocomplete")).toBe("one-time-code");
  expect(input.getAttribute("maxlength")).toBe("7");
});

test("allowRecovery=false: không có nút Dùng mã khôi phục", () => {
  renderForm({ allowRecovery: false });
  expect(screen.queryByRole("button", { name: "Dùng mã khôi phục" })).toBeNull();
});

test("mã khôi phục gửi nguyên văn sau khi bỏ khoảng trắng", async () => {
  const { send, onDone } = renderForm();
  fireEvent.click(screen.getByRole("button", { name: "Dùng mã khôi phục" }));
  fillAndSubmit(/Mã khôi phục/, " 7KQ2-M9XD ");
  await waitFor(() => expect(send).toHaveBeenCalledWith("7KQ2-M9XD"));
  await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
});

test("mã khôi phục ngắn: báo lỗi và không gửi", () => {
  const { send } = renderForm();
  fireEvent.click(screen.getByRole("button", { name: "Dùng mã khôi phục" }));
  fillAndSubmit(/Mã khôi phục/, "7KQ2");
  expect(screen.getByText("Mã khôi phục không đúng hoặc đã dùng.")).toBeTruthy();
  expect(send).not.toHaveBeenCalled();
});

test("mã khôi phục thiếu một ký tự có gạch: báo lỗi và không gửi", () => {
  const { send } = renderForm();
  fireEvent.click(screen.getByRole("button", { name: "Dùng mã khôi phục" }));
  fillAndSubmit(/Mã khôi phục/, "7KQ2-M9X");
  expect(screen.getByText("Mã khôi phục không đúng hoặc đã dùng.")).toBeTruthy();
  expect(send).not.toHaveBeenCalled();
});
