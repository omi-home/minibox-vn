import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { RoleList, type RoleRow } from "./RoleList";
import { permissionGroups } from "../model/permissions";

const owner: RoleRow = {
  code: "owner",
  name: "Chủ shop",
  description: "Cấu hình, phân quyền, duyệt, báo cáo",
  permissions: ["identity.staff.read", "identity.staff.manage", "identity.assignment.manage", "identity.role.read", "identity.role.manage", "identity.audit.read"],
  holderCount: 1,
};
const technical: RoleRow = {
  code: "technical",
  name: "Kỹ thuật",
  description: "Tích hợp, đồng bộ, lỗi, tác vụ nền",
  permissions: ["identity.staff.read", "identity.audit.read"],
  holderCount: 1,
};
const sales: RoleRow = { code: "sales", name: "Bán hàng và CSKH", description: "Tạo và xác nhận đơn, giải quyết yêu cầu", permissions: [], holderCount: 0 };
const warehouse: RoleRow = { code: "warehouse", name: "Nhân viên kho", description: "Nhập, xuất, giữ hàng", permissions: [], holderCount: 2 };
const roles = [owner, technical, sales, warehouse];

afterEach(cleanup);

const table = () => within(screen.getByRole("table", { name: "Danh sách vai trò" }));
const rows = () =>
  table()
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("cell").map((c) => c.textContent));

test("bảng hiện tên và mô tả, số quyền, số người giữ; chưa có quyền hoặc chưa giao thì ghi rõ", () => {
  render(<RoleList roles={roles} />);
  expect(screen.getByRole("heading", { level: 1, name: "Vai trò" })).toBeTruthy();
  expect(rows()).toEqual([
    ["Chủ shopCấu hình, phân quyền, duyệt, báo cáo", "6/6 quyền", "1 người"],
    ["Kỹ thuậtTích hợp, đồng bộ, lỗi, tác vụ nền", "2/6 quyền", "1 người"],
    ["Bán hàng và CSKHTạo và xác nhận đơn, giải quyết yêu cầu", "Chưa có quyền", "Chưa giao"],
    ["Nhân viên khoNhập, xuất, giữ hàng", "Chưa có quyền", "2 người"],
  ]);
});

test("tên vai trò dẫn tới /roles/<mã>", () => {
  render(<RoleList roles={roles} />);
  expect(table().getByRole("link", { name: "Chủ shop" }).getAttribute("href")).toBe("/roles/owner");
  expect(table().getByRole("link", { name: "Bán hàng và CSKH" }).getAttribute("href")).toBe("/roles/sales");
});

test("danh mục quyền có đủ 6 mã, cờ sensitive đúng với thao tác nhạy cảm", () => {
  expect(permissionGroups.map((g) => [g.group, g.items.map((i) => [i.code, i.sensitive])])).toEqual([
    ["Nhân viên", [["identity.staff.read", false], ["identity.staff.manage", true], ["identity.assignment.manage", true]]],
    ["Vai trò", [["identity.role.read", false], ["identity.role.manage", true]]],
    ["Nhật ký", [["identity.audit.read", false]]],
  ]);
});
