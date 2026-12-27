import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Card } from "./Card";

afterEach(cleanup);

test("có tiêu đề và nội dung trong một section", () => {
  render(<Card title="Vai trò và phạm vi">Nội dung thẻ</Card>);
  const heading = screen.getByRole("heading", { name: "Vai trò và phạm vi" });
  expect(heading.parentElement?.tagName).toBe("SECTION");
  expect(screen.getByText("Nội dung thẻ")).toBeTruthy();
});

test("có action thì nút nằm cùng hàng với tiêu đề", () => {
  render(<Card title="Vai trò và phạm vi" action={<button type="button">Sửa phân công</button>}>Nội dung thẻ</Card>);
  const heading = screen.getByRole("heading", { name: "Vai trò và phạm vi" });
  const button = screen.getByRole("button", { name: "Sửa phân công" });
  expect(heading.parentElement).toBe(button.parentElement);
});

test("không có action thì tiêu đề là con trực tiếp của section, không bọc thêm div", () => {
  render(<Card title="Tài khoản">Nội dung thẻ</Card>);
  const heading = screen.getByRole("heading", { name: "Tài khoản" });
  expect(heading.parentElement?.tagName).toBe("SECTION");
});
