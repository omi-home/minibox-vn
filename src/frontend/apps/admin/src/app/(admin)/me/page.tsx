import type { ReactNode } from "react";
import { redirect } from "next/navigation";
import { Box } from "@minibox/ui";
import { PasswordForm } from "@/features/profile/components/PasswordForm";
import { MfaBadge } from "@/features/staff/components/StaffBadges";
import { getSession } from "@/shared/use-cases/session";
import { messages } from "@/shared/model/messages";

/**
 * Thẻ có tiêu đề của trang hồ sơ.
 *
 * @param props - `title` là tiêu đề thẻ, `children` là nội dung thẻ.
 * @returns Khối có tiêu đề.
 */
const Card = ({ title, children }: { title: string; children: ReactNode }) => (
  <Box asChild className="space-y-4">
    <section>
      <h2 className="font-display text-base font-semibold">{title}</h2>
      {children}
    </section>
  </Box>
);

/**
 * Một dòng thông tin: tên ở trên, giá trị ở dưới hoặc bên phải.
 *
 * @param props - `term` là tên dòng, `children` là giá trị.
 * @returns Cặp `dt` và `dd`.
 */
const Row = ({ term, children }: { term: string; children: ReactNode }) => (
  <div className="grid gap-1 sm:grid-cols-[11rem_1fr] sm:items-center">
    <dt className="text-sm text-muted">{term}</dt>
    <dd className="text-sm font-medium">{children}</dd>
  </div>
);

/**
 * Trang Hồ sơ của tôi (`/me`): thông tin tài khoản đọc từ phiên, và form đổi mật khẩu. Chưa đăng nhập thì về `/login`.
 *
 * @returns Thông tin tài khoản và form đổi mật khẩu.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const MePage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  const { displayName, email, roles, mfaEnabled } = session.user;
  return (
    <div className="grid w-full items-start gap-6 px-4 py-6 sm:px-6 lg:grid-cols-2 lg:px-8">
      <Card title={messages.profile.account}>
        <dl className="space-y-3">
          <Row term={messages.profile.name}>{displayName}</Row>
          <Row term={messages.profile.email}>{email}</Row>
          <Row term={messages.profile.roles}>
            {roles.length === 0 ? (
              <span className="text-muted">{messages.profile.noRoles}</span>
            ) : (
              <ul className="space-y-1">
                {roles.map((role) => (
                  <li key={role.code}>
                    {role.name}: <span className="font-normal text-muted">{[...role.farms, ...role.warehouses].join(", ") || messages.assignment.scopeAll}</span>
                  </li>
                ))}
              </ul>
            )}
          </Row>
          <Row term={messages.profile.mfa}>
            <MfaBadge enabled={mfaEnabled} />
          </Row>
        </dl>
      </Card>
      <Card title={messages.profile.password}>
        <PasswordForm />
      </Card>
    </div>
  );
};

export default MePage;
