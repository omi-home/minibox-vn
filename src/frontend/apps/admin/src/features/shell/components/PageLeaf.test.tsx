import { cleanup, render } from "@testing-library/react";
import { useLayoutEffect } from "react";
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

test("tên đã được báo trước khi vẽ: useLayoutEffect của component cha thấy đã báo Đỗ Ánh", () => {
  const report = vi.fn();
  const seen: unknown[][] = [];
  const Parent = () => {
    useLayoutEffect(() => {
      seen.push(...report.mock.calls);
    }, []);
    return <PageLeaf label="Đỗ Ánh" />;
  };
  render(
    <PageLeafContext.Provider value={report}>
      <Parent />
    </PageLeafContext.Provider>,
  );
  expect(seen).toEqual([["Đỗ Ánh"]]);
});
