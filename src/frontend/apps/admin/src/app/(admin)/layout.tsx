import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import type { ReactNode } from "react";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { Shell } from "@/features/shell/components/Shell";
import { getSession } from "@/shared/use-cases/session";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";

/**
 * Layout của các trang quản trị: khung theo quyền và hộp thoại xác thực lại; chưa đăng nhập thì về `/login`.
 *
 * @param props - `children` là nội dung trang hiện tại.
 * @returns Khung trang admin.
 */
const AdminLayout = async ({ children }: { children: ReactNode }) => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  const { displayName, email, permissions } = session.user;
  return (
    <Shell displayName={displayName} email={email} permissions={permissions} theme={themeOf((await cookies()).get(THEME_COOKIE)?.value)}>
      <StepUpProvider>{children}</StepUpProvider>
    </Shell>
  );
};

export default AdminLayout;
