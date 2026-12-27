import { cookies } from "next/headers";
import { AuthCard } from "@/features/auth/components/AuthCard";
import { MfaForm } from "@/features/auth/components/MfaForm";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";

/**
 * Trang nhập mã xác thực hai lớp sau đăng nhập (`/mfa`); đúng thì vào trang chủ.
 *
 * @returns Trang nhập mã.
 */
const MfaPage = async () => {
  const jar = await cookies();
  return (
    <AuthCard title={messages.auth.mfaTitle} description={messages.auth.mfaDescription} theme={themeOf(jar.get(THEME_COOKIE)?.value)}>
      <MfaForm />
    </AuthCard>
  );
};

export default MfaPage;
