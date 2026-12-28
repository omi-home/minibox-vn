import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { AssignmentEditor } from "./AssignmentEditor";
import type { Draft } from "../model/assignments";

afterEach(cleanup);

const roles = [
  { code: "owner", name: "Chủ shop" },
  { code: "warehouse", name: "Nhân viên kho" },
  { code: "qc", name: "QC và bảo hành" },
];
const stock: Draft = { role: "warehouse", limited: true, farms: "", warehouses: "kho-hn" };
const qc: Draft = { role: "qc", limited: false, farms: "", warehouses: "" };

const renderEditor = (initial: Draft[], showErrors = false) => {
  const onChange = vi.fn<(drafts: Draft[]) => void>();
  const Host = () => {
    const [value, setValue] = useState(initial);
    return (
      <AssignmentEditor
        value={value}
        roles={roles}
        showErrors={showErrors}
        onChange={(next) => {
          onChange(next);
          setValue(next);
        }}
      />
    );
  };
  render(<Host />);
  return onChange;
};

const row = (n: number) => within(screen.getByRole("group", { name: `Phân công ${n}` }));
const role = (n: number) => row(n).getByRole("combobox", { name: /Vai trò/ }) as HTMLSelectElement;
const radio = (n: number, name: string) => row(n).getByRole("radio", { name }) as HTMLButtonElement;
const state = (n: number) => ["Toàn hệ thống", "Chỉ farm hoặc kho được giao"].map((name) => [radio(n, name).getAttribute("aria-checked"), radio(n, name).disabled]);
const input = (n: number, name: string) => row(n).getByRole("textbox", { name }) as HTMLInputElement;

test("mỗi phân công có ô vai trò, phạm vi; ô mã chỉ hiện khi giới hạn", () => {
  renderEditor([stock, qc]);
  expect([...role(1).options].map((o) => [o.value, o.textContent])).toEqual([["", "Chọn vai trò"], ["owner", "Chủ shop"], ["warehouse", "Nhân viên kho"], ["qc", "QC và bảo hành"]]);
  expect([role(1).value, role(2).value]).toEqual(["warehouse", "qc"]);
  expect(input(1, "Mã kho").value).toBe("kho-hn");
  expect(input(1, "Mã farm").value).toBe("");
  expect(row(2).queryByRole("textbox")).toBeNull();
});

test("đổi vai trò, phạm vi và mã chỉ sửa đúng phân công đó", () => {
  const onChange = renderEditor([stock, qc]);
  fireEvent.click(radio(2, "Chỉ farm hoặc kho được giao"));
  fireEvent.change(input(2, "Mã farm"), { target: { value: "farm-01" } });
  fireEvent.change(input(2, "Mã kho"), { target: { value: "kho-hcm" } });
  fireEvent.change(role(2), { target: { value: "" } });
  expect(onChange).toHaveBeenLastCalledWith([stock, { role: "", limited: true, farms: "farm-01", warehouses: "kho-hcm" }]);
  fireEvent.click(radio(1, "Toàn hệ thống"));
  expect(onChange.mock.lastCall?.[0][0]).toEqual({ ...stock, limited: false });
});

test("thêm và gỡ phân công", () => {
  const onChange = renderEditor([stock, qc]);
  fireEvent.click(screen.getByRole("button", { name: "Thêm vai trò" }));
  expect(onChange).toHaveBeenLastCalledWith([stock, qc, { role: "", limited: false, farms: "", warehouses: "" }]);
  fireEvent.click(screen.getByRole("button", { name: "Gỡ phân công 1" }));
  expect(onChange).toHaveBeenLastCalledWith([qc, { role: "", limited: false, farms: "", warehouses: "" }]);
});

test("chọn Chủ shop thì khóa phạm vi ở Toàn hệ thống", () => {
  renderEditor([stock]);
  expect(state(1)).toEqual([["false", false], ["true", false]]);
  fireEvent.change(role(1), { target: { value: "owner" } });
  expect(state(1)).toEqual([["true", true], ["false", true]]);
  expect(row(1).queryByRole("textbox")).toBeNull();
});

test("showErrors hiện đúng câu lỗi ở từng phân công", () => {
  renderEditor([{ ...qc, role: "" }, stock, stock, { ...stock, role: "qc", warehouses: "" }], true);
  expect([1, 2, 3, 4].map((n) => row(n).queryByRole("alert")?.textContent ?? "")).toEqual([
    "Hãy chọn một vai trò.",
    "",
    "Vai trò này đã có ở trên. Gộp phạm vi vào một phân công.",
    "Nhập ít nhất một mã farm hoặc kho.",
  ]);
});

test("chưa bấm lưu thì không hiện lỗi", () => {
  renderEditor([{ ...qc, role: "" }, { ...stock, warehouses: "SAI" }]);
  expect(screen.queryByRole("alert")).toBeNull();
});
