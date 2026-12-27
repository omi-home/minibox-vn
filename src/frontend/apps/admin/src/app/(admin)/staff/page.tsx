import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { StaffList } from "@/features/staff/components/StaffList";
import { listStaff } from "@/features/staff/use-cases/listStaff";
import { can } from "@/shared/model/access";
import { getSession } from "@/shared/use-cases/session";

/**
 * Trang Nhân viên (`/staff`): đọc danh sách ở server; chưa đăng nhập thì về `/login`, thiếu quyền đọc thì báo.
 *
 * @returns Danh sách nhân viên hoặc thông báo thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const StaffPage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.staff.read")) return <Forbidden />;
  const staff = await listStaff();
  const names = new Map(staff.flatMap((s) => s.assignments.map((a) => [a.roleCode, a.roleName] as const)));
  const roles = [...names].map(([code, name]) => ({ code, name })).sort((a, b) => a.name.localeCompare(b.name, "vi"));
  return <StaffList staff={staff} roles={roles} canCreate={can(session.user, "identity.staff.manage")} />;
};

export default StaffPage;
