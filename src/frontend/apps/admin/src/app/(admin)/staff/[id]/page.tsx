import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { PageLeaf } from "@/features/shell/components/PageLeaf";
import { EditAssignments } from "@/features/staff/components/EditAssignments";
import { StaffActions } from "@/features/staff/components/StaffActions";
import { StaffDetail } from "@/features/staff/components/StaffDetail";
import { can } from "@/shared/model/access";
import { bff } from "@/shared/api/bff";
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
  const client = await bff();
  const staff = await client.GET("/api/staff/{id}", { params: { path: { id } } });
  // 400: id trong URL không phải UUID, bị bộ kiểm hợp đồng chặn.
  if (staff.response.status === 404 || staff.response.status === 400) return <StaffDetail />;
  if (!staff.data) throw new Error(`bff-admin trả ${staff.response.status}`);
  const actions = can(session.user, "identity.staff.manage") ? <StaffActions staff={staff.data} /> : undefined;
  // Hai lời gọi này không phụ thuộc nhau; mỗi lời gọi chỉ chạy khi có quyền của nó.
  const [roles, audit] = await Promise.all([
    can(session.user, "identity.assignment.manage") && can(session.user, "identity.role.read") ? client.GET("/api/roles") : undefined,
    can(session.user, "identity.audit.read") ? client.GET("/api/audit", { params: { query: { subjectId: id } } }) : undefined,
  ]);
  if (roles && !roles.data) throw new Error(`bff-admin trả ${roles.response.status}`);
  if (audit && !audit.data) throw new Error(`bff-admin trả ${audit.response.status}`);
  const rolesAction = roles?.data ? <EditAssignments staff={staff.data} roles={roles.data.items} /> : undefined;
  return (
    <>
      <PageLeaf label={staff.data.displayName} />
      <StaffDetail staff={staff.data} activity={audit?.data?.items} rolesAction={rolesAction}>
        {actions}
      </StaffDetail>
    </>
  );
};

export default StaffDetailPage;
