import { redirect } from "next/navigation";
import { PasswordForm } from "@/features/profile/components/PasswordForm";
import { MfaBadge } from "@/features/staff/components/StaffBadges";
import { Card } from "@/shared/components/Card";
import { DetailRow } from "@/shared/components/DetailRow";
import { messages } from "@/shared/model/messages";
import { scopeText } from "@/shared/model/scopeText";
import { getSession } from "@/shared/use-cases/session";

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
          <DetailRow term={messages.profile.name}>{displayName}</DetailRow>
          <DetailRow term={messages.profile.email}>{email}</DetailRow>
          <DetailRow term={messages.profile.roles}>
            {roles.length === 0 ? (
              <span className="text-muted">{messages.profile.noRoles}</span>
            ) : (
              <ul className="space-y-1">
                {roles.map((role) => (
                  <li key={role.code}>
                    {role.name}: <span className="font-normal text-muted">{scopeText(role)}</span>
                  </li>
                ))}
              </ul>
            )}
          </DetailRow>
          <DetailRow term={messages.profile.mfa}>
            <MfaBadge enabled={mfaEnabled} />
          </DetailRow>
        </dl>
      </Card>
      <Card title={messages.profile.password}>
        <PasswordForm />
      </Card>
    </div>
  );
};

export default MePage;
