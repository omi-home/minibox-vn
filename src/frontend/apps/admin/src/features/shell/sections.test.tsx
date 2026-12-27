import { afterEach, beforeEach, expect, test } from "vitest";
import { can } from "@/shared/access";
import type { SessionUser } from "@/shared/bff";
import { type Section, sections, sectionsFor } from "./sections";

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

test("can so đúng mã quyền của người dùng", () => {
  const user: SessionUser = { id: "1", email: "duc@minibox.test", displayName: "Đức", kind: "staff", permissions: ["identity.staff.read", "identity.role.read"], roles: [], mfaEnabled: true };
  expect(can(user, "identity.role.read")).toBe(true);
  expect(can(user, "identity.role.manage")).toBe(false);
});
