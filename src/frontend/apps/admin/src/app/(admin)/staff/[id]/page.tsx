import { redirect } from "next/navigation";
import { listAudit } from "@/features/audit/use-cases/listAudit";
import { listRoles } from "@/features/roles/use-cases/listRoles";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { PageLeaf } from "@/features/shell/components/PageLeaf";
import { EditAssignments } from "@/features/staff/components/EditAssignments";
import { StaffActions } from "@/features/staff/components/StaffActions";
import { StaffDetail } from "@/features/staff/components/StaffDetail";
import { readStaff } from "@/features/staff/use-cases/readStaff";
import { can } from "@/shared/model/access";
import { getSession } from "@/shared/use-cases/session";

/**
 * Trang Chi tiết nhân viên (`/staff/[id]`): chưa đăng nhập thì về `/login`, thiếu quyền đọc nhân viên thì báo.
 * Nhật ký chỉ đọc khi có `identity.audit.read`; nút sửa phân công cần cả `identity.assignment.manage` và `identity.role.read`.
 *
 * @param props - `params` chứa `id` của nhân viên.
 * @returns Chi tiết nhân viên, thông báo không tìm thấy hoặc thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const StaffDetailPage = async ({ params }: { params: Promise<{ id: string }> }) => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.staff.read")) return <Forbidden />;
  const { id } = await params;
  const staff = await readStaff(id);
  if (!staff) return <StaffDetail />;
  const actions = can(session.user, "identity.staff.manage") ? <StaffActions staff={staff} /> : undefined;
  // Hai lời gọi này không phụ thuộc nhau; mỗi lời gọi chỉ chạy khi có quyền của nó.
  const [roles, audit] = await Promise.all([
    can(session.user, "identity.assignment.manage") && can(session.user, "identity.role.read") ? listRoles() : undefined,
    can(session.user, "identity.audit.read") ? listAudit({ subjectId: id }) : undefined,
  ]);
  const rolesAction = roles ? <EditAssignments staff={staff} roles={roles} /> : undefined;
  return (
    <>
      <PageLeaf label={staff.displayName} />
      <StaffDetail staff={staff} activity={audit?.items} rolesAction={rolesAction}>
        {actions}
      </StaffDetail>
    </>
  );
};

export default StaffDetailPage;
