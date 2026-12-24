"use client";
import { Alert, Button, Input } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { errorText } from "@/shared/api";
import { messages } from "@/shared/messages";

/** Mã lỗi của BFF khi email hoặc mật khẩu sai (`code` trong ProblemDetails). */
const INVALID_CREDENTIALS = "invalid_credentials";

/** Mã lỗi của BFF khi bị tạm dừng vì sai quá nhiều lần (`code` trong ProblemDetails). */
const TOO_MANY_ATTEMPTS = "too_many_attempts";

/**
 * Số giây chờ từ header `Retry-After`; vắng mặt hay không hợp lệ thì chờ một phút.
 *
 * @param response - Response lỗi 429.
 * @returns Số giây khóa gửi, ít nhất 1.
 */
const waitSeconds = (response: Response): number => {
  const seconds = Number(response.headers.get("Retry-After"));
  return Number.isFinite(seconds) && seconds > 0 ? seconds : 60;
};

/**
 * Form đăng nhập bằng email và mật khẩu; thành công thì vào trang chủ.
 *
 * @param props - `activated` bật dòng báo đã đặt mật khẩu (từ `?activated=1`).
 * @returns Form đăng nhập.
 */
export const LoginForm = ({ activated = false }: { activated?: boolean }) => {
  const router = useRouter();
  const [error, setError] = useState<string>();
  const [lockout, setLockout] = useState<string>();
  const [locked, setLocked] = useState(false);
  const [lockedUntil, setLockedUntil] = useState(0);
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const password = useRef<HTMLInputElement>(null);

  // Khóa gửi tự mở khi hết thời gian chờ của lần 429 gần nhất.
  useEffect(() => {
    if (!locked) return;
    const remaining = lockedUntil - Date.now();
    const unlock = () => {
      setLocked(false);
      setLockout(undefined);
    };
    if (remaining <= 0) {
      unlock();
      return;
    }
    const timer = setTimeout(unlock, remaining);
    return () => clearTimeout(timer);
  }, [locked, lockedUntil]);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (sending.current || locked) return;
    sending.current = true;
    setBusy(true);
    setError(undefined);
    setLockout(undefined);
    const form = new FormData(e.currentTarget);
    let failure: string | undefined;
    let lockoutText: string | undefined;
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
      if (res.status === 429 && problem.code === TOO_MANY_ATTEMPTS) {
        lockoutText = errorText(problem, res);
        setLockedUntil(Date.now() + waitSeconds(res) * 1000);
        setLocked(true);
      } else {
        failure = res.status === 401 && problem.code === INVALID_CREDENTIALS ? messages.auth.invalidCredentials : messages.auth.unavailable;
      }
    } catch {
      failure = messages.auth.unavailable;
    }
    sending.current = false;
    setBusy(false);
    if (lockoutText !== undefined) {
      setError(undefined);
      setLockout(lockoutText);
      setLocked(true);
    } else {
      setError(failure);
    }
    if (password.current) {
      password.current.value = "";
      password.current.focus();
    }
  };

  return (
    <form onSubmit={submit} className="space-y-5">
      {activated && <Alert tone="success" title={messages.auth.activated} />}
      {locked && lockout && (
        <Alert tone="warning" title={messages.auth.loginLockedTitle}>
          {lockout}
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
