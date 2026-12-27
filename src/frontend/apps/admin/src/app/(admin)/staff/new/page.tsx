import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { PageLeaf } from "@/features/shell/components/PageLeaf";
import { StaffForm } from "@/features/staff/components/StaffForm";
import { can } from "@/shared/model/access";
import { bff } from "@/shared/api/bff";
import { getSession } from "@/shared/use-cases/session";
import { messages } from "@/shared/model/messages";

/**
 * Trang Thêm nhân viên (`/staff/new`): chưa đăng nhập thì về `/login`, thiếu quyền quản lý nhân viên thì báo.
 * Danh sách vai trò chỉ đọc khi được giao phân công và được xem vai trò.
 *
 * @returns Form thêm nhân viên hoặc thông báo thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const NewStaffPage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.staff.manage")) return <Forbidden />;
  const canAssign = can(session.user, "identity.assignment.manage") && can(session.user, "identity.role.read");
  let roles: { code: string; name: string }[] = [];
  if (canAssign) {
    const { data, response } = await (await bff()).GET("/api/roles");
    if (!data) throw new Error(`bff-admin trả ${response.status}`);
    roles = data.items.map(({ code, name }) => ({ code, name }));
  }
  return (
    <>
      <PageLeaf label={messages.staff.add} />
      <StaffForm roles={roles} canAssign={canAssign} />
    </>
  );
};

export default NewStaffPage;
