import { Button, EmptyState } from "@minibox/ui";
import Link from "next/link";
import { redirect } from "next/navigation";
import { RoleEditor } from "@/features/roles/components/RoleEditor";
import { readRole } from "@/features/roles/use-cases/readRole";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { PageLeaf } from "@/features/shell/components/PageLeaf";
import { can } from "@/shared/model/access";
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
  const role = await readRole(code);
  if (!role) {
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
  // key theo version: dữ liệu mới thì bỏ bản nháp và câu báo cũ.
  return (
    <>
      <PageLeaf label={role.name} />
      <RoleEditor key={`${role.code}:${role.version}`} role={role} canEdit={can(session.user, "identity.role.manage")} />
    </>
  );
};

export default RolePage;
