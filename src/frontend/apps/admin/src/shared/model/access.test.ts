import { expect, test } from "vitest";
import { can } from "./access";
import type { SessionUser } from "./session";

test("can so đúng mã quyền của người dùng", () => {
  const user: SessionUser = { id: "1", email: "duc@minibox.test", displayName: "Đức", kind: "staff", permissions: ["identity.staff.read", "identity.role.read"], roles: [], mfaEnabled: true };
  expect(can(user, "identity.role.read")).toBe(true);
  expect(can(user, "identity.role.manage")).toBe(false);
});
