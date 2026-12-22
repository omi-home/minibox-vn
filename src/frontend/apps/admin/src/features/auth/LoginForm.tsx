"use client";
import { Button, Input } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { type FormEvent, useRef, useState } from "react";
import { messages } from "@/shared/messages";

/** Mã lỗi của BFF khi email hoặc mật khẩu sai (`code` trong ProblemDetails). */
const INVALID_CREDENTIALS = "invalid_credentials";

/**
 * Form đăng nhập bằng email và mật khẩu; thành công thì vào trang chủ.
 *
 * @param props - `activated` bật dòng báo đã đặt mật khẩu (từ `?activated=1`).
 * @returns Form đăng nhập.
 */
export const LoginForm = ({ activated = false }: { activated?: boolean }) => {
  const router = useRouter();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const password = useRef<HTMLInputElement>(null);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setError(undefined);
    const form = new FormData(e.currentTarget);
    let failure: string | undefined;
    try {
      const res = await fetch("/api/auth/login", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ identifier: form.get("identifier"), password: form.get("password") }),
      });
      if (res.ok) {
        router.replace("/");
        router.refresh();
        return;
      }
      const problem = (await res.json().catch(() => ({}))) as { code?: string };
      failure = res.status === 401 && problem.code === INVALID_CREDENTIALS ? messages.auth.invalidCredentials : messages.auth.unavailable;
    } catch {
      failure = messages.auth.unavailable;
    }
    sending.current = false;
    setBusy(false);
    setError(failure);
    if (password.current) {
      password.current.value = "";
      password.current.focus();
    }
  };

  return (
    <form onSubmit={submit} className="space-y-5">
      {activated && (
        <p role="status" className="text-sm text-muted">
          {messages.auth.activated}
        </p>
      )}
      <Input label={messages.auth.email} name="identifier" type="email" autoComplete="username" autoFocus required />
      <Input ref={password} label={messages.auth.password} name="password" type="password" autoComplete="current-password" required error={error} />
      <Button type="submit" loading={busy} className="w-full">
        {messages.auth.submit}
      </Button>
    </form>
  );
};
