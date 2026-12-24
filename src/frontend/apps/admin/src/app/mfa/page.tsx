"use client";
import { useRouter } from "next/navigation";
import { AuthCard } from "@/features/auth/AuthCard";
import { CodeForm } from "@/features/auth/CodeForm";
import { errorText } from "@/shared/api";
import { messages } from "@/shared/messages";

/**
 * Trang nhập mã xác thực hai lớp sau đăng nhập (`/mfa`); đúng thì vào trang chủ.
 *
 * @returns Trang nhập mã.
 */
const MfaPage = () => {
  const router = useRouter();
  return (
    <AuthCard title={messages.auth.mfaTitle} description={messages.auth.mfaDescription} theme="system">
      <CodeForm
        submitLabel={messages.auth.verifySubmit}
        onDone={() => {
          router.replace("/");
          router.refresh();
        }}
        send={async (code) => {
          const res = await fetch("/api/auth/mfa/verify", {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({ code }),
          });
          if (res.ok) return undefined;
          const problem = (await res.json().catch(() => ({}))) as { code?: string };
          return errorText(problem, res);
        }}
      />
      <p className="text-center text-sm text-muted">{messages.auth.mfaLostHint}</p>
    </AuthCard>
  );
};

export default MfaPage;
