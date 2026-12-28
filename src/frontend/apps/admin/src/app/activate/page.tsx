import { cookies } from "next/headers";
import { ActivateForm } from "@/features/auth/components/ActivateForm";
import { AuthCard } from "@/features/auth/components/AuthCard";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";

/**
 * Trang kích hoạt tài khoản (`/activate#token=...`): nhân viên đặt mật khẩu lần đầu.
 *
 * @returns Trang kích hoạt.
 */
const ActivatePage = async () => {
  const jar = await cookies();
  return (
    <AuthCard title={messages.auth.activateTitle} description={messages.auth.activateDescription} theme={themeOf(jar.get(THEME_COOKIE)?.value)}>
      <ActivateForm />
    </AuthCard>
  );
};

export default ActivatePage;
