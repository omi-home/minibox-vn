"use client";

import { Alert, Button } from "@minibox/ui";
import { messages } from "@/shared/model/messages";

/**
 * Trang lỗi: hiện khi BFF hoặc trang gặp lỗi; có nút thử lại, không đăng xuất người dùng.
 *
 * @param props - `reset` render lại đoạn lỗi.
 * @returns Thông báo lỗi và nút thử lại.
 */
const ErrorPage = ({ reset }: { error: Error; reset: () => void }) => (
  <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-4 p-6">
    <Alert tone="danger" title={messages.error.title}>
      {messages.error.description}
    </Alert>
    <Button onClick={reset}>{messages.error.retry}</Button>
  </main>
);

export default ErrorPage;
