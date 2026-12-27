/** Người dùng của phiên đã qua MFA, do bff-admin trả kèm quyền và các phân công vai trò. */
export type SessionUser = {
  id: string;
  email: string;
  displayName: string;
  kind: "customer" | "staff";
  permissions: string[];
  roles: { code: string; name: string; farms: string[]; warehouses: string[] }[];
  mfaEnabled: boolean;
};

/** Phiên do bff-admin trả (`GET /api/session`): `signed_in` kèm người dùng; các trạng thái còn lại không kèm người dùng. */
export type Session =
  | { state: "anonymous" }
  | { state: "signed_in"; user: SessionUser }
  | { state: "mfa_required" }
  | { state: "mfa_setup_required" };
