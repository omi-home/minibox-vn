import { cookies } from "next/headers";
import { AuthCard } from "@/features/auth/components/AuthCard";
import { LoginForm } from "@/features/auth/components/LoginForm";
import { messages } from "@/shared/model/messages";
import { THEME_COOKIE, themeOf } from "@/shared/model/theme";

/**
 * Trang đăng nhập (`/login`); `?activated=1` báo vừa đặt mật khẩu xong.
 *
 * @param props - `searchParams` của Next.
 * @returns Trang đăng nhập.
 */
const LoginPage = async ({ searchParams }: { searchParams: Promise<{ activated?: string }> }) => {
  const [{ activated }, jar] = await Promise.all([searchParams, cookies()]);
  return (
    <AuthCard title={messages.auth.loginTitle} description={messages.auth.loginDescription} theme={themeOf(jar.get(THEME_COOKIE)?.value)}>
      <LoginForm activated={activated === "1"} />
    </AuthCard>
  );
};

export default LoginPage;
