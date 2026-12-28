import { CaretRightIcon } from "@phosphor-icons/react/ssr";
import { Box, EmptyState, PageHeader } from "@minibox/ui";
import Link from "next/link";
import { redirect } from "next/navigation";
import { sectionsFor } from "@/features/shell/components/Sections";
import { getSession } from "@/shared/use-cases/session";
import { messages } from "@/shared/model/messages";

/**
 * Trang chủ (`/`): chào người đăng nhập, kèm thẻ của từng mục họ được vào; chưa đăng nhập thì về `/login`.
 *
 * @returns Trang chủ.
 */
const HomePage = async () => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  const { displayName, permissions, roles } = session.user;
  const allowed = sectionsFor(permissions);
  return (
    <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader title={messages.shell.greeting(displayName)} description={roles.map((r) => r.name).join(", ")} />
      {allowed.length ? (
        <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {allowed.map((s) => (
            <li key={s.href}>
              <Box asChild interactive className="flex h-full items-start gap-4">
                <Link href={s.href}>
                  <span aria-hidden className="grid size-10 shrink-0 place-items-center rounded-box bg-accent text-accent-foreground [&_svg]:size-5">
                    {s.icon}
                  </span>
                  <span className="flex-1 space-y-1">
                    <span className="block font-display font-semibold">{s.label}</span>
                    <span className="block text-sm text-muted">{s.description}</span>
                  </span>
                  <CaretRightIcon aria-hidden className="mt-1 size-4 text-muted" />
                </Link>
              </Box>
            </li>
          ))}
        </ul>
      ) : (
        <EmptyState title={messages.shell.emptyTitle} description={messages.shell.emptyDescription} />
      )}
    </div>
  );
};

export default HomePage;
