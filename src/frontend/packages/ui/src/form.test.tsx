import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test } from "vitest";
import { Checkbox, Input, PasswordInput, QuantityInput, RadioGroup, Select, Switch, Textarea } from ".";

afterEach(cleanup);

test("ô dùng được nền trắng, chỉ ô bị khoá mới nền xám (không nhầm là disabled)", () => {
  render(
    <>
      <Input label="Mở" />
      <Input label="Khoá" disabled />
    </>,
  );
  const open = screen.getByRole("textbox", { name: "Mở" }).className.split(" ");
  expect(open).toContain("bg-surface-raised");
  expect(open).not.toContain("bg-surface-sunken");
  expect(open).toContain("disabled:bg-surface-sunken");
});

test("ngày giờ dùng input native, textarea có nhãn", () => {
  render(
    <>
      <Input label="Ngày giao" type="date" />
      <Input label="Hẹn lúc" type="datetime-local" />
      <Textarea label="Ghi chú" />
    </>,
  );
  expect(screen.getByLabelText("Ngày giao").getAttribute("type")).toBe("date");
  expect(screen.getByLabelText("Hẹn lúc").getAttribute("type")).toBe("datetime-local");
  expect(screen.getByRole("textbox", { name: "Ghi chú" }).tagName).toBe("TEXTAREA");
});

test("select native có nhãn, placeholder chọn sẵn và không chọn lại được", () => {
  render(
    <Select label="Tỉnh/thành" placeholder="Chọn tỉnh/thành">
      <option value="hn">Hà Nội</option>
      <option value="hcm">TP. Hồ Chí Minh</option>
    </Select>,
  );
  const select = screen.getByRole("combobox", { name: "Tỉnh/thành" }) as HTMLSelectElement;
  expect(select.value).toBe("");
  expect((select.options[0] as HTMLOptionElement).disabled).toBe(true);
  fireEvent.change(select, { target: { value: "hcm" } });
  expect(select.value).toBe("hcm");
});

const Qty = ({ max }: { max?: number }) => {
  const [v, setV] = useState(1);
  return <QuantityInput label="Số lượng" value={v} onChange={setV} max={max} />;
}

test("số lượng: nút −/+ trong [min, max], gõ tay được kẹp khi rời ô", () => {
  render(<Qty max={3} />);
  const input = screen.getByRole("textbox", { name: "Số lượng" }) as HTMLInputElement;
  const dec = screen.getByRole("button", { name: "Giảm" }) as HTMLButtonElement;
  const inc = screen.getByRole("button", { name: "Tăng" }) as HTMLButtonElement;
  expect(dec.disabled).toBe(true);
  fireEvent.click(inc);
  fireEvent.click(inc);
  expect(input.value).toBe("3");
  expect(inc.disabled).toBe(true);
  fireEvent.change(input, { target: { value: "9a" } });
  fireEvent.blur(input);
  expect(input.value).toBe("3");
  fireEvent.change(input, { target: { value: "0" } });
  fireEvent.blur(input);
  expect(input.value).toBe("1");
});

test("checkbox và switch có nhãn, bấm thì đổi trạng thái", () => {
  render(
    <>
      <Checkbox label="Đồng ý điều khoản" />
      <Switch label="Nhận thông báo đơn" />
    </>,
  );
  const cb = screen.getByRole("checkbox", { name: "Đồng ý điều khoản" });
  fireEvent.click(cb);
  expect(cb.getAttribute("aria-checked")).toBe("true");
  const sw = screen.getByRole("switch", { name: "Nhận thông báo đơn" });
  fireEvent.click(sw);
  expect(sw.getAttribute("aria-checked")).toBe("true");
});

test("nhóm radio dạng thẻ: có tên nhóm, chọn một", () => {
  render(
    <RadioGroup
      label="Giao hàng"
      variant="card"
      defaultValue="std"
      options={[
        { value: "std", label: "Tiêu chuẩn", aside: "22.000 ₫" },
        { value: "fast", label: "Nhanh", aside: "35.000 ₫" },
      ]}
    />,
  );
  expect(screen.getByRole("radiogroup", { name: "Giao hàng" })).toBeTruthy();
  const fast = screen.getByRole("radio", { name: /Nhanh/ });
  fireEvent.click(fast);
  expect(fast.getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("radio", { name: /Tiêu chuẩn/ }).getAttribute("aria-checked")).toBe("false");
});

test("nhóm radio dạng chip: nằm ngang, giá trị khoá không chọn được và có mô tả cho trình đọc màn hình, chọn một", () => {
  render(
    <RadioGroup
      label="Cỡ"
      variant="chips"
      defaultValue="m"
      options={[
        { value: "s", label: "S", disabled: true, description: "hết" },
        { value: "m", label: "M" },
        { value: "l", label: "L" },
      ]}
    />,
  );
  const group = screen.getByRole("radiogroup", { name: "Cỡ" });
  expect(group.className).toContain("flex-wrap");
  const small = screen.getByRole("radio", { name: /^Ss*hết$/ });
  expect(small.hasAttribute("disabled")).toBe(true);
  const large = screen.getByRole("radio", { name: "L" });
  fireEvent.click(large);
  expect(large.getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("radio", { name: "M" }).getAttribute("aria-checked")).toBe("false");
});

test("ô mật khẩu: nút hiện/ẩn đổi type, có aria-pressed và nhãn đã dịch, không gửi form", () => {
  render(
    <form>
      <PasswordInput label="Mật khẩu" showLabel="Show password" hideLabel="Hide password" />
    </form>,
  );
  const input = screen.getByLabelText("Mật khẩu");
  expect(input.getAttribute("type")).toBe("password");
  const toggle = screen.getByRole("button", { name: "Show password" });
  expect(toggle.getAttribute("type")).toBe("button");
  fireEvent.click(toggle);
  expect(input.getAttribute("type")).toBe("text");
  expect(screen.getByRole("button", { name: "Hide password" }).getAttribute("aria-pressed")).toBe("true");
});
