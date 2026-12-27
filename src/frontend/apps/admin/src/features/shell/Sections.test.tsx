import { afterEach, beforeEach, expect, test } from "vitest";
import { type Section, sections, sectionsFor } from "./Sections";

const fake: Section[] = [
  { href: "/staff", label: "Nhân viên", description: "a", permission: "identity.staff.read", icon: null },
  { href: "/roles", label: "Vai trò", description: "b", permission: "identity.role.read", icon: null },
  { href: "/audit", label: "Nhật ký", description: "c", permission: "identity.audit.read", icon: null },
];
const real = [...sections];
beforeEach(() => void sections.splice(0, sections.length, ...fake));
afterEach(() => void sections.splice(0, sections.length, ...real));

test("sectionsFor chỉ giữ mục có quyền, theo thứ tự khai báo", () => {
  expect(sectionsFor(["identity.audit.read", "identity.staff.read"])).toEqual([fake[0], fake[2]]);
  expect(sectionsFor(["identity.staff.manage"])).toEqual([]);
  expect(sectionsFor([])).toEqual([]);
});

test("mục Nhân viên cần identity.staff.read", () => {
  sections.splice(0, sections.length, ...real);
  expect(sectionsFor(["identity.staff.read"]).map((s) => [s.href, s.label, s.description])).toEqual([["/staff", "Nhân viên", "Tạo tài khoản, giao vai trò."]]);
  expect(sectionsFor(["identity.staff.manage"])).toEqual([]);
});

test("mục Vai trò cần identity.role.read", () => {
  sections.splice(0, sections.length, ...real);
  expect(sectionsFor(["identity.role.read"]).map((s) => [s.href, s.label, s.description])).toEqual([["/roles", "Vai trò", "Xem nhóm quyền của từng vai trò."]]);
  expect(sectionsFor(["identity.staff.read"]).map((s) => s.href)).toEqual(["/staff"]);
});

test("mục Nhật ký cần identity.audit.read", () => {
  sections.splice(0, sections.length, ...real);
  expect(sectionsFor(["identity.audit.read"]).map((s) => [s.href, s.label, s.description])).toEqual([["/audit", "Nhật ký", "Ai đã làm gì, lúc nào, trước và sau."]]);
  expect(sectionsFor(["identity.role.read"]).map((s) => s.href)).toEqual(["/roles"]);
});
