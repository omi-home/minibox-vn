import { cookies } from "next/headers";
import { AuthCard } from "@/features/auth/components/AuthCard";
import { MfaSetup } from "@/features/auth/components/MfaSetup";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";

/**
 * Trang bật xác thực hai lớp lần đầu (`/mfa/setup`).
 *
 * @returns Trang bật hai lớp.
 */
const MfaSetupPage = async () => {
  const jar = await cookies();
  return (
    <AuthCard title={messages.auth.setupTitle} description={messages.auth.setupDescription} theme={themeOf(jar.get(THEME_COOKIE)?.value)}>
      <MfaSetup />
    </AuthCard>
  );
};

export default MfaSetupPage;
