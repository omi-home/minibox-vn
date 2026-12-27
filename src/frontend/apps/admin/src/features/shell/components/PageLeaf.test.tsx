import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { PageLeaf, PageLeafContext } from "./PageLeaf";

afterEach(cleanup);

test("báo tên khi vào, báo tên mới khi đổi, xóa khi rời; không vẽ gì", () => {
  const report = vi.fn();
  const view = (label: string) => (
    <PageLeafContext.Provider value={report}>
      <PageLeaf label={label} />
    </PageLeafContext.Provider>
  );
  const { container, rerender, unmount } = render(view("Đỗ Ánh"));
  expect(container.innerHTML).toBe("");
  expect(report.mock.calls).toEqual([["Đỗ Ánh"]]);
  rerender(view("Lê Đức"));
  expect(report.mock.calls.at(-1)).toEqual(["Lê Đức"]);
  unmount();
  expect(report.mock.calls.at(-1)).toEqual([undefined]);
});
