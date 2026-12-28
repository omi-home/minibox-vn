import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { RecoveryCodes } from "./RecoveryCodes";

const navigateFullPage = vi.fn<(href: string) => void>();
vi.mock("@/shared/use-cases/navigate", () => ({ navigateFullPage: (href: string) => navigateFullPage(href) }));

const CODES = [
  "7KQ2-M9XD", "R4TN-8WPA", "C6HV-2JYE", "X9BF-5LRM", "3DSG-K7QU",
  "P8ZA-4NTC", "H2WE-9VKX", "M5YJ-6BDR", "T7LC-3FGP", "Q4UX-8HSN",
];
const enter = () => screen.getByRole("button", { name: "Vào trang quản trị" });

const writeText = vi.fn<(text: string) => Promise<void>>();
beforeEach(() => vi.stubGlobal("navigator", { clipboard: { writeText } }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  writeText.mockReset();
  navigateFullPage.mockReset();
});

test("hiện đủ 10 mã theo đúng thứ tự", () => {
  render(<RecoveryCodes codes={CODES} />);
  const list = screen.getByRole("list", { name: "Mã khôi phục" });
  expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual(CODES);
});

test("nút vào trang quản trị khóa tới khi tick Tôi đã lưu các mã này", () => {
  render(<RecoveryCodes codes={CODES} />);
  expect(enter().getAttribute("disabled")).not.toBeNull();
  fireEvent.click(enter());
  expect(navigateFullPage).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole("checkbox", { name: "Tôi đã lưu các mã này" }));
  expect(enter().getAttribute("disabled")).toBeNull();
  fireEvent.click(enter());
  expect(navigateFullPage).toHaveBeenCalledTimes(1);
  expect(navigateFullPage).toHaveBeenCalledWith("/");
});

test("tải về là file minibox-ma-khoi-phuc.txt chứa đủ 10 mã", () => {
  render(<RecoveryCodes codes={CODES} />);
  const link = screen.getByRole("link", { name: "Tải về" });
  expect(link.getAttribute("download")).toBe("minibox-ma-khoi-phuc.txt");
  const text = decodeURIComponent(link.getAttribute("href")!.split(",")[1]!);
  expect(text.split("\n")).toEqual(CODES);
});

test("clipboard bị chặn thì nút chép báo Hãy chép bằng tay", async () => {
  writeText.mockRejectedValueOnce(new DOMException("denied", "NotAllowedError"));
  render(<RecoveryCodes codes={CODES} />);
  fireEvent.click(screen.getByRole("button", { name: "Sao chép mã" }));
  expect(await screen.findByRole("button", { name: "Hãy chép bằng tay" })).toBeTruthy();
});
