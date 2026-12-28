import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Price, ProductMedia, SpecLabel, formatVnd } from ".";

afterEach(cleanup);

test("định dạng VND kiểu Việt Nam", () => {
  expect(formatVnd(14500)).toBe("14.500 ₫");
  expect(formatVnd(1250000)).toBe("1.250.000 ₫");
});

test("giá: giá cũ gạch ngang có nhãn đọc được, giá cọc riêng dòng", () => {
  render(<Price value={189000} compareAt={229000} deposit={60000} />);
  expect(screen.getByText("189.000 ₫")).toBeTruthy();
  expect(screen.getByText("229.000 ₫").closest("s")).not.toBeNull();
  expect(screen.getByText(/Giá cũ/)).toBeTruthy();
  expect(screen.getByText(/Cọc 60.000 ₫/)).toBeTruthy();
});

test("khung ảnh sản phẩm: có ảnh dùng alt; chưa có ảnh hiện khối thay thế có tên", () => {
  render(
    <>
      <ProductMedia src="/a.png" alt="Đèn ngủ khối lập phương" />
      <ProductMedia alt="Chậu cây lục giác" />
    </>,
  );
  expect(screen.getByRole("img", { name: "Đèn ngủ khối lập phương" }).tagName).toBe("IMG");
  expect(screen.getByRole("img", { name: "Chậu cây lục giác" }).tagName.toLowerCase()).toBe("svg");
});

test("tem hộp hiện cặp thông số", () => {
  render(<SpecLabel items={[{ label: "Vật liệu", value: "PLA mờ" }, { label: "Kích thước", value: "12 × 12 × 14 cm" }]} />);
  expect(screen.getByText("Vật liệu").tagName).toBe("DT");
  expect(screen.getByText("12 × 12 × 14 cm").tagName).toBe("DD");
});

test("ảnh có nền dùng fit=cover phủ kín khung", () => {
  render(<ProductMedia src="/b.jpg" alt="Bình hoa tổ ong" fit="cover" />);
  expect(screen.getByRole("img", { name: "Bình hoa tổ ong" }).className).toContain("object-cover");
});
