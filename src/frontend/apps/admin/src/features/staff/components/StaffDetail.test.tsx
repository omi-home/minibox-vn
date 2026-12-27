import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { actionLabel, valueLabel } from "@/features/audit/model/actions";
import { StaffDetail, type StaffProfile } from "./StaffDetail";

afterEach(cleanup);

const staff: StaffProfile = {
  id: "2",
  displayName: "Đỗ Ánh",
  email: "anh@minibox.test",
  status: "active",
  mfaEnabled: true,
  version: 7,
  lastSignInAt: "2026-12-23T00:40:00Z",
  assignments: [
    { roleCode: "warehouse", roleName: "Nhân viên kho", farms: [], warehouses: ["kho-hn", "kho-hcm"] },
    { roleCode: "production", roleName: "Điều phối sản xuất", farms: ["farm-01"], warehouses: [] },
    { roleCode: "sales", roleName: "Bán hàng và CSKH", farms: [], warehouses: [] },
  ],
};

const entry = (n: number, action: string, actorName?: string) => ({ id: `a${n}`, at: `2026-12-22T1${n}:20:00Z`, action, actorName });
const card = (name: string) => screen.getByRole("heading", { level: 2, name }).closest("section") as HTMLElement;
const items = (name: string) => within(card(name)).getAllByRole("listitem").map((li) => li.textContent);
const terms = () => [...card("Tài khoản").querySelectorAll("dt")].map((dt) => [dt.textContent, dt.nextElementSibling?.textContent]);

test("phạm vi có mã thì dùng font-mono; toàn hệ thống thì không", () => {
  render(<StaffDetail staff={staff} />);
  expect(screen.getByText("kho-hn, kho-hcm").className).toContain("font-mono");
  expect(screen.getByText("Toàn hệ thống").className).not.toContain("font-mono");
});

test("hiện tên, email, vai trò kèm phạm vi, trạng thái, MFA và lần đăng nhập", () => {
  render(<StaffDetail staff={staff} />);
  expect(screen.getByRole("heading", { level: 1, name: "Đỗ Ánh" })).toBeTruthy();
  expect(screen.getByText("anh@minibox.test")).toBeTruthy();
  expect(items("Vai trò và phạm vi")).toEqual(["Nhân viên khokho-hn, kho-hcm", "Điều phối sản xuấtfarm-01", "Bán hàng và CSKHToàn hệ thống"]);
  expect(screen.getByRole("link", { name: "Nhân viên kho" }).getAttribute("href")).toBe("/roles/warehouse");
  expect(terms()).toEqual([["Trạng thái", "Đang hoạt động"], ["Xác thực hai lớp", "Đã bật"], ["Đăng nhập gần nhất", "07:40 23/12/2026"]]);
  expect(card("Tài khoản").lastElementChild?.tagName).toBe("DL");
  expect(screen.queryByText("Chưa kích hoạt")).toBeNull();
});

test("chưa giao vai trò, chưa bật MFA, chưa đăng nhập, đã khóa", () => {
  render(<StaffDetail staff={{ ...staff, status: "locked", mfaEnabled: false, lastSignInAt: undefined, assignments: [] }} />);
  expect(within(card("Vai trò và phạm vi")).getByText("Chưa giao vai trò nào.")).toBeTruthy();
  expect(terms()).toEqual([["Trạng thái", "Đã khóa"], ["Xác thực hai lớp", "Chưa bật"], ["Đăng nhập gần nhất", "Chưa có"]]);
  expect(screen.queryByText("Chưa kích hoạt")).toBeNull();
});

test("pending: báo link có hạn 24 giờ", () => {
  render(<StaffDetail staff={{ ...staff, status: "pending" }} />);
  const notice = screen.getByRole("status");
  expect(notice.textContent).toBe("Chưa kích hoạtLink có hạn 24 giờ. Nếu link hết hạn hoặc thất lạc, hãy cấp link mới.");
});

test("có nhật ký: 5 hoạt động đầu, ghi người thực hiện khi là người khác", () => {
  const activity = [
    entry(6, "login", "Đỗ Ánh"),
    entry(5, "assignment_changed", "Đức"),
    entry(4, "mfa_failed"),
    entry(3, "staff_unlocked", "Đức"),
    entry(2, "mfa_enrolled", "Đỗ Ánh"),
    entry(1, "staff_created", "Đức"),
  ];
  render(<StaffDetail staff={staff} activity={activity} />);
  expect(items("Hoạt động gần đây")).toEqual([
    "Đăng nhập23:20 22/12/2026",
    "Đổi phân công, bởi Đức22:20 22/12/2026",
    "Nhập sai mã xác thực hai lớp21:20 22/12/2026",
    "Mở khóa tài khoản, bởi Đức20:20 22/12/2026",
    "Bật xác thực hai lớp19:20 22/12/2026",
  ]);
});

test("nhật ký rỗng thì báo chưa có; không truyền nhật ký thì ẩn khối", () => {
  render(<StaffDetail staff={staff} activity={[]} />);
  expect(within(card("Hoạt động gần đây")).getByText("Chưa có hoạt động nào.")).toBeTruthy();
  cleanup();
  render(<StaffDetail staff={staff} />);
  expect(screen.queryByText("Hoạt động gần đây")).toBeNull();
});

test("rolesAction nằm ở đầu thẻ vai trò, không nằm ở thẻ khác", () => {
  render(<StaffDetail staff={staff} rolesAction={<button type="button">Sửa</button>} />);
  const header = card("Vai trò và phạm vi").querySelector("h2")!.parentElement!;
  expect(within(header).getByRole("button", { name: "Sửa" })).toBeTruthy();
  expect(within(card("Tài khoản")).queryByRole("button", { name: "Sửa" })).toBeNull();
});

test("children nằm trong khối Tài khoản", () => {
  render(
    <StaffDetail staff={staff}>
      <button type="button">Khóa tài khoản</button>
    </StaffDetail>,
  );
  expect(within(card("Tài khoản")).getByRole("button", { name: "Khóa tài khoản" })).toBeTruthy();
});

test("không có nhân viên: Không tìm thấy nhân viên, kèm đường về danh sách", () => {
  render(<StaffDetail />);
  expect(screen.getByRole("heading", { name: "Không tìm thấy nhân viên" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Về danh sách" }).getAttribute("href")).toBe("/staff");
  expect(screen.queryByText("Tài khoản")).toBeNull();
});

test("nhãn thao tác theo prototype; mã lạ giữ nguyên", () => {
  expect(
    ["login", "login_failed", "mfa_enrolled", "password_changed", "mfa_failed", "staff_created", "staff_locked", "staff_unlocked", "link_issued", "assignment_changed", "role_changed", "la_lam"].map(actionLabel),
  ).toEqual([
    "Đăng nhập",
    "Đăng nhập sai",
    "Bật xác thực hai lớp",
    "Đổi mật khẩu",
    "Nhập sai mã xác thực hai lớp",
    "Tạo nhân viên",
    "Khóa tài khoản",
    "Mở khóa tài khoản",
    "Cấp lại link kích hoạt",
    "Đổi phân công",
    "Sửa quyền vai trò",
    "la_lam",
  ]);
});

test("nhãn giá trị: mã quyền và trạng thái; chuỗi khác giữ nguyên", () => {
  expect(
    [
      "identity.staff.read",
      "identity.staff.manage",
      "identity.assignment.manage",
      "identity.role.read",
      "identity.role.manage",
      "identity.audit.read",
      "pending",
      "active",
      "locked",
      "Nhân viên kho: kho-hn",
    ].map(valueLabel),
  ).toEqual([
    "Xem nhân viên",
    "Quản lý tài khoản",
    "Phân công vai trò",
    "Xem vai trò",
    "Sửa quyền của vai trò",
    "Xem nhật ký",
    "Chờ kích hoạt",
    "Đang hoạt động",
    "Đã khóa",
    "Nhân viên kho: kho-hn",
  ]);
});
