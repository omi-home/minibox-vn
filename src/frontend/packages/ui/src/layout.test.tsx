import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { PageHeader, ShopShell } from ".";

afterEach(cleanup);

const nav = [
  { href: "/", label: "Trang chủ", current: true },
  { href: "/danh-muc", label: "Danh mục" },
];

test("khung shop: link bỏ qua tới nội dung, banner, main, giỏ có số", () => {
  render(
    <ShopShell nav={nav} cartCount={2}>
      Nội dung
    </ShopShell>,
  );
  const skip = screen.getByRole("link", { name: "Bỏ qua tới nội dung" });
  expect(skip.getAttribute("href")).toBe("#noi-dung");
  expect(screen.getByRole("banner")).toBeTruthy();
  expect(screen.getByRole("main").id).toBe("noi-dung");
  expect(screen.getByRole("link", { name: "Giỏ hàng, 2 sản phẩm" })).toBeTruthy();
});

test("đầu trang có h1, mô tả và hành động", () => {
  render(<PageHeader title="Đơn sản xuất" description="Đơn in theo mẫu đã nhận cọc" action={<button type="button">Tạo đơn</button>} />);
  expect(screen.getByRole("heading", { level: 1, name: "Đơn sản xuất" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Tạo đơn" })).toBeTruthy();
});


test("khung shop theo ngôn ngữ của trang: nhãn, đường dẫn và footer riêng", () => {
  render(
    <ShopShell
      nav={nav}
      cartCount={1}
      homeHref="/en"
      cartHref="/en/cart"
      labels={{ skip: "Skip to content", navigation: "Main", home: "Minibox, home", cart: (count) => `Cart, ${count} items` }}
      footer={<p>Footer riêng</p>}
    >
      Nội dung
    </ShopShell>,
  );
  expect(screen.getByRole("link", { name: "Skip to content" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Minibox, home" }).getAttribute("href")).toBe("/en");
  expect(screen.getByRole("link", { name: "Cart, 1 items" }).getAttribute("href")).toBe("/en/cart");
  expect(screen.getAllByRole("navigation", { name: "Main" })).toHaveLength(2);
  expect(screen.getByRole("contentinfo").textContent).toBe("Footer riêng");
});
