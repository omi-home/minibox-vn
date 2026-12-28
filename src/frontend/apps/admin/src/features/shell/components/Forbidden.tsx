import { Button, EmptyState, PageHeader } from "@minibox/ui";
import Link from "next/link";
import { messages } from "@/shared/model/messages";

/**
 * Nội dung trang khi người dùng không có quyền xem, kèm đường về trang chủ.
 *
 * @returns Thông báo thiếu quyền.
 */
export const Forbidden = () => (
  <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
    <PageHeader title={messages.forbidden.title} />
    <EmptyState
      title={messages.forbidden.emptyTitle}
      description={messages.forbidden.emptyDescription}
      action={
        <Button asChild>
          <Link href="/">{messages.forbidden.backHome}</Link>
        </Button>
      }
    />
  </div>
);
