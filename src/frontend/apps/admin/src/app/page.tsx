import { EmptyState, PageHeader } from "@minibox/ui";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { Shell } from "@/features/shell/Shell";
import { getSession } from "@/shared/bff";
import { messages } from "@/shared/messages";
import { THEME_COOKIE, themeOf } from "@/shared/theme";

/**
 * Trang chủ (`/`): chào người đăng nhập trong khung admin; chưa đăng nhập thì về `/login`.
 *
 * @returns Trang chủ.
 */
const HomePage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  const { displayName, email } = session.user;
  return (
    <Shell displayName={displayName} email={email} theme={themeOf((await cookies()).get(THEME_COOKIE)?.value)}>
      <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
        <PageHeader title={messages.shell.greeting(displayName)} description={email} />
        <EmptyState title={messages.shell.emptyTitle} description={messages.shell.emptyDescription} />
      </div>
    </Shell>
  );
};

export default HomePage;
