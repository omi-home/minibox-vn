import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { cubeFaviconSvg, flyToCart, Logo } from ".";

afterEach(cleanup);

test("logo là ảnh có tên Minibox, kèm chữ thương hiệu", () => {
  render(<Logo />);
  expect(screen.getByRole("img", { name: "Minibox" })).toBeTruthy();
  expect(screen.getByText("inibox")).toBeTruthy();
});

test("logo rút gọn chỉ còn khối M khi withWordmark=false", () => {
  const { container } = render(<Logo withWordmark={false} title="Về trang chủ Minibox" />);
  expect(screen.getByRole("img", { name: "Về trang chủ Minibox" })).toBeTruthy();
  expect(screen.queryByText("inibox")).toBeNull();
  expect(container.querySelector('.logo-cube [data-face="mark"]')).toBeTruthy();
});

test("ac663 logo dùng khối hộp isometric của trang đăng nhập: chữ M nằm trên mặt phải", () => {
  const { container } = render(<Logo withWordmark={false} />);
  const faces = [...container.querySelectorAll(".logo-cube svg [data-face]")].map((face) => face.getAttribute("data-face"));
  expect(faces).toEqual(expect.arrayContaining(["left", "right", "lid-top", "mark"]));
  const xs = container.querySelector('[data-face="mark"]')!.getAttribute("points")!.split(" ").map((point) => Number(point.split(",")[0]));
  expect(Math.min(...xs)).toBeGreaterThan(0);
});

test("flyToCart thả hộp chữ M bay vào giỏ rồi dọn đi; không có giỏ thì bỏ qua", async () => {
  const button = document.createElement("button");
  document.body.append(button);
  await flyToCart(button);
  expect(document.querySelector(".cart-fly")).toBeNull();

  const cart = document.createElement("a");
  cart.setAttribute("data-cart-target", "");
  document.body.append(cart);
  let land!: () => void;
  const animate = vi.fn(() => ({ finished: new Promise<void>((r) => (land = r)) }));
  Element.prototype.animate = animate as unknown as Element["animate"];
  const flight = flyToCart(button);
  expect(document.querySelector('.cart-fly .logo-cube [data-face="mark"]')).toBeTruthy();
  land();
  await flight;
  expect(document.querySelector(".cart-fly")).toBeNull();
  expect(animate).toHaveBeenLastCalledWith(expect.any(Array), expect.objectContaining({ duration: 420 }));
  button.remove();
  cart.remove();
});

test("ac663 favicon shop và admin sinh từ cùng hình khối của logo (vitest -u để ghi lại khi đổi hình)", async () => {
  await expect(cubeFaviconSvg).toMatchFileSnapshot("../../../apps/shop/src/app/icon.svg");
  await expect(cubeFaviconSvg).toMatchFileSnapshot("../../../apps/admin/src/app/icon.svg");
});
