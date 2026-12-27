"use client";
import { Alert, Button, Input } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { messages } from "@/shared/model/messages";
import { signIn } from "../use-cases/signIn";

/**
 * Form đăng nhập bằng email và mật khẩu; thành công thì vào trang chủ.
 *
 * @param props - `activated` bật dòng báo đã đặt mật khẩu (từ `?activated=1`).
 * @returns Form đăng nhập.
 */
export const LoginForm = ({ activated = false }: { activated?: boolean }) => {
  const router = useRouter();
  const [error, setError] = useState<string>();
  const [lockout, setLockout] = useState<{ text: string; until: number }>();
  const locked = lockout !== undefined;
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const password = useRef<HTMLInputElement>(null);

  // Khóa gửi tự mở khi hết thời gian chờ của lần 429 gần nhất.
  useEffect(() => {
    if (!lockout) return;
    const timer = setTimeout(() => setLockout(undefined), Math.max(0, lockout.until - Date.now()));
    return () => clearTimeout(timer);
  }, [lockout]);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (sending.current || locked) return;
    sending.current = true;
    setBusy(true);
    setError(undefined);
    const form = new FormData(e.currentTarget);
    const result = await signIn(String(form.get("identifier")), String(form.get("password")));
    if ("ok" in result) {
      router.replace("/");
      router.refresh();
      return;
    }
    if ("lockout" in result) setLockout({ text: result.lockout.text, until: Date.now() + result.lockout.seconds * 1000 });
    sending.current = false;
    setBusy(false);
    setError("failure" in result ? result.failure : undefined);
    if (password.current) {
      password.current.value = "";
      password.current.focus();
    }
  };

  return (
    <form onSubmit={submit} className="space-y-5">
      {activated && <Alert tone="success" title={messages.auth.activated} />}
      {lockout && (
        <Alert tone="warning" title={messages.auth.loginLockedTitle}>
          {lockout.text}
        </Alert>
      )}
      <Input label={messages.auth.email} name="identifier" type="email" autoComplete="username" autoFocus required />
      <Input ref={password} label={messages.auth.password} name="password" type="password" autoComplete="current-password" required error={error} />
      <Button type="submit" loading={busy} disabled={locked} className="w-full">
        {messages.auth.submit}
      </Button>
    </form>
  );
};
