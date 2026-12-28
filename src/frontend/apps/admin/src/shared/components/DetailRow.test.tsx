import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { DetailRow } from "./DetailRow";

afterEach(cleanup);

test("có cặp dt là tên dòng và dd là giá trị", () => {
  render(
    <dl>
      <DetailRow term="Email">ánh@minibox.vn</DetailRow>
    </dl>,
  );
  expect(screen.getByText("Email").tagName).toBe("DT");
  expect(screen.getByText("ánh@minibox.vn").tagName).toBe("DD");
});

test("giá trị dài được ngắt dòng", () => {
  render(
    <dl>
      <DetailRow term="Đối tượng">kho-hn-kho-hcm-farm-01-farm-02</DetailRow>
    </dl>,
  );
  expect(screen.getByText("kho-hn-kho-hcm-farm-01-farm-02").className).toContain("break-words");
});
