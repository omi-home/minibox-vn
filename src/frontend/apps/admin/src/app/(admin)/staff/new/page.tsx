import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/Forbidden";
import { StaffForm } from "@/features/staff/StaffForm";
import { can } from "@/shared/access";
import { bff, getSession } from "@/shared/bff";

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
  if (!canAssign) return <StaffForm roles={[]} canAssign={false} />;
  const { data, response } = await (await bff()).GET("/api/roles");
  if (!data) throw new Error(`bff-admin trả ${response.status}`);
  return <StaffForm roles={data.items.map(({ code, name }) => ({ code, name }))} canAssign />;
};

export default NewStaffPage;
