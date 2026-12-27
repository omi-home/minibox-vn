import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { RoleList } from "@/features/roles/components/RoleList";
import { can } from "@/shared/model/access";
import { bff } from "@/shared/api/bff";
import { getSession } from "@/shared/use-cases/session";

/**
 * Trang Vai trò (`/roles`): chưa đăng nhập thì về `/login`, thiếu quyền `identity.role.read` thì báo thiếu quyền.
 *
 * @returns Danh sách vai trò hoặc thông báo thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const RolesPage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.role.read")) return <Forbidden />;
  const { data, response } = await (await bff()).GET("/api/roles");
  if (!data) throw new Error(`bff-admin trả ${response.status}`);
  return <RoleList roles={data.items} />;
};

export default RolesPage;
