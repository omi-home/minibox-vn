import { Button, EmptyState } from "@minibox/ui";
import Link from "next/link";
import { redirect } from "next/navigation";
import { RoleEditor } from "@/features/roles/components/RoleEditor";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { PageLeaf } from "@/features/shell/components/PageLeaf";
import { can } from "@/shared/model/access";
import { bff } from "@/shared/api/bff";
import { getSession } from "@/shared/use-cases/session";
import { messages } from "@/shared/model/messages";

/**
 * Trang một vai trò (`/roles/[code]`): chưa đăng nhập thì về `/login`, thiếu quyền `identity.role.read` thì báo;
 * sửa được khi có thêm `identity.role.manage`.
 *
 * @param props - `params` chứa `code` của vai trò.
 * @returns Trang sửa quyền, thông báo không tìm thấy hoặc thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const RolePage = async ({ params }: { params: Promise<{ code: string }> }) => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.role.read")) return <Forbidden />;
  const { code } = await params;
  const { data, response } = await (await bff()).GET("/api/roles/{code}", { params: { path: { code } } });
  // 400: mã trong URL sai mẫu, bị bộ kiểm hợp đồng chặn.
  if (response.status === 404 || response.status === 400) {
    return (
      <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
        <EmptyState
          title={messages.roleEditor.notFound}
          action={
            <Button asChild>
              <Link href="/roles">{messages.roleEditor.backToList}</Link>
            </Button>
          }
        />
      </div>
    );
  }
  if (!data) throw new Error(`bff-admin trả ${response.status}`);
  // key theo version: dữ liệu mới thì bỏ bản nháp và câu báo cũ.
  return (
    <>
      <PageLeaf label={data.name} />
      <RoleEditor key={`${data.code}:${data.version}`} role={data} canEdit={can(session.user, "identity.role.manage")} />
    </>
  );
};

export default RolePage;
