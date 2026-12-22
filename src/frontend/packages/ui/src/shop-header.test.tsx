import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { AccountMenu, HeaderSearch } from ".";

afterEach(cleanup);

test("menu tài khoản: avatar mở menu có liên kết, nhóm lựa chọn hiển thị, đăng xuất tách cuối", () => {
  const onCurrency = vi.fn();
  const onLogout = vi.fn();
  render(
    <AccountMenu
      label="Tài khoản, đã đăng nhập"
      name="Nguyễn Mai Anh"
      items={[
        { label: "Đăng xuất", onSelect: onLogout, tone: "danger" },
        { label: "Tài khoản của tôi", href: "/tai-khoan" },
      ]}
      preferences={[{ label: "Tiền tệ hiển thị", choice: { value: "VND", options: [{ value: "VND", label: "Đồng" }, { value: "USD", label: "Đô la" }], onChange: onCurrency } }]}
    />,
  );
  const trigger = screen.getByRole("button", { name: "Tài khoản, đã đăng nhập" });
  expect(trigger.querySelector("[data-initials]")?.getAttribute("data-initials")).toBe("MA");
  fireEvent.keyDown(trigger, { key: "Enter" });
  const items = screen.getAllByRole("menuitem").map((item) => item.textContent);
  expect(items).toEqual(["Tài khoản của tôi", "Đăng xuất"]);
  expect(screen.getByRole("menuitem", { name: "Tài khoản của tôi" }).getAttribute("href")).toBe("/tai-khoan");
  fireEvent.click(screen.getByRole("menuitemradio", { name: /Đô la/ }));
  expect(onCurrency).toHaveBeenCalledWith("USD");
});

test("tìm kiếm trên header: form GET q tới trang kết quả, nút kính lúp mở hộp tìm", () => {
  render(<HeaderSearch action="/en/tim-kiem" label="Search products" placeholder="Search" closeLabel="Close search" />);
  expect(screen.getByRole("search").getAttribute("action")).toBe("/en/tim-kiem");
  fireEvent.click(screen.getByRole("button", { name: "Search products" }));
  const dialog = screen.getByRole("dialog", { name: "Search products" });
  expect(within(dialog).getByRole("searchbox", { name: "Search products" })).toBe(document.activeElement);
});
