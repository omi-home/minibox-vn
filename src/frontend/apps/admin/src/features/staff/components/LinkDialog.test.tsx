import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { LinkDialog } from "./LinkDialog";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const url = "https://admin.minibox.test/activate#token=tok-anh";
const show = (fresh: boolean) => {
  const onClose = vi.fn();
  render(<LinkDialog name="Đức Ánh" url={url} fresh={fresh} onClose={onClose} />);
  return onClose;
};

test("tài khoản mới: tiêu đề, cảnh báo chỉ hiện một lần và link", () => {
  show(true);
  expect(screen.getByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
  expect(screen.getByText("Gửi link này cho người đó qua kênh riêng. Link dùng một lần, hạn 24 giờ.")).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toBe("Link chỉ hiện một lầnĐóng hộp thoại này thì không xem lại được, chỉ cấp được link mới.");
  expect(screen.getByText(url).tagName).toBe("CODE");
});

test("cấp lại link: tiêu đề Link mới", () => {
  show(false);
  expect(screen.getByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeTruthy();
});

test("Sao chép link chép đúng link", async () => {
  const writeText = vi.fn(async () => {});
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  const onClose = show(true);
  fireEvent.click(screen.getByRole("button", { name: "Sao chép link" }));
  expect(await screen.findByText("Đã chép")).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith(url);
  expect(onClose).not.toHaveBeenCalled();
});

test("nút Đóng, nút X và phím Esc đều gọi onClose", () => {
  const onClose = show(true);
  const [first, second] = screen.getAllByRole("button", { name: "Đóng" });
  fireEvent.click(first!);
  fireEvent.click(second!);
  fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
  expect(onClose).toHaveBeenCalledTimes(3);
});
