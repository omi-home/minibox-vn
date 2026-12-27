import { redirect } from "next/navigation";
import { Forbidden } from "@/features/shell/Forbidden";
import { StaffActions } from "@/features/staff/StaffActions";
import { StaffDetail } from "@/features/staff/StaffDetail";
import { can } from "@/shared/access";
import { bff, getSession } from "@/shared/bff";

/**
 * Trang Chi tiết nhân viên (`/staff/[id]`): chưa đăng nhập thì về `/login`, thiếu quyền đọc nhân viên thì báo.
 * Nhật ký chỉ đọc khi có `identity.audit.read`.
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
  if (!can(session.user, "identity.audit.read")) return <StaffDetail staff={staff.data}>{actions}</StaffDetail>;
  const audit = await client.GET("/api/audit", { params: { query: { subjectId: id } } });
  if (!audit.data) throw new Error(`bff-admin trả ${audit.response.status}`);
  return (
    <StaffDetail staff={staff.data} activity={audit.data.items}>
      {actions}
    </StaffDetail>
  );
};

export default StaffDetailPage;
