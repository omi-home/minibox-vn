"use client";
import { Alert, Button, Input } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { messages } from "@/shared/model/messages";

/** Mã lỗi của BFF khi link kích hoạt hỏng, đã dùng hoặc hết hạn. */
const LINK_INVALID = "activation_link_invalid";

/** Mã lỗi mật khẩu của BFF và câu hiện dưới ô `Mật khẩu mới`. */
const passwordErrors: Record<string, string> = {
  password_too_short: messages.auth.passwordTooShort,
  password_too_long: messages.auth.passwordTooLong,
  password_too_common: messages.auth.passwordTooCommon,
};

/**
 * Form đặt mật khẩu lần đầu. Token lấy từ `location.hash` (`#token=...`) rồi xóa khỏi thanh địa chỉ;
 * thiếu token hoặc link hỏng thì thay form bằng cảnh báo.
 *
 * @returns Form kích hoạt tài khoản, hoặc cảnh báo link không còn hiệu lực.
 */
export const ActivateForm = () => {
  const router = useRouter();
  // undefined: chưa đọc hash; "": không có token.
  const [token, setToken] = useState<string>();
  const [invalid, setInvalid] = useState(false);
  const [error, setError] = useState<{ field: "password" | "confirm" | "form"; text: string }>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);

  useEffect(() => {
    // Hash không có token (đã xóa, hoặc lần chạy thứ hai của StrictMode) không được ghi đè token đang giữ.
    const read = () => {
      const found = new URLSearchParams(window.location.hash.slice(1)).get("token");
      if (found) {
        setToken(found);
        setInvalid(false);
        setError(undefined);
        window.history.replaceState(null, "", window.location.pathname + window.location.search);
      } else setToken((current) => current ?? "");
    };
    read();
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);

  if (token === undefined) return null;
  if (!token || invalid) {
    return (
      <Alert tone="danger" title={messages.auth.linkInvalidTitle}>
        {messages.auth.linkInvalidDescription}
      </Alert>
    );
  }

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (sending.current) return;
    const form = new FormData(e.currentTarget);
    const password = String(form.get("password"));
    if (password !== form.get("confirm")) {
      setError({ field: "confirm", text: messages.auth.mismatch });
      return;
    }
    sending.current = true;
    setBusy(true);
    setError(undefined);
    let failure: typeof error;
    try {
      const res = await fetch("/api/auth/activate", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ token, password }),
      });
      if (res.ok) {
        router.replace("/login?activated=1");
        return;
      }
      const { code = "" } = (await res.json().catch(() => ({}))) as { code?: string };
      if (code === LINK_INVALID) {
        sending.current = false;
        setBusy(false);
        setInvalid(true);
        return;
      }
      failure = passwordErrors[code] ? { field: "password", text: passwordErrors[code] } : { field: "form", text: messages.auth.unavailable };
    } catch {
      failure = { field: "form", text: messages.auth.unavailable };
    }
    sending.current = false;
    setBusy(false);
    setError(failure);
  };

  return (
    <form onSubmit={submit} className="space-y-5">
      <Input
        label={messages.auth.newPassword}
        name="password"
        type="password"
        autoComplete="new-password"
        autoFocus
        required
        hint={messages.auth.newPasswordHint}
        error={error?.field === "password" ? error.text : undefined}
      />
      <Input
        label={messages.auth.confirmPassword}
        name="confirm"
        type="password"
        autoComplete="new-password"
        required
        error={error?.field === "confirm" ? error.text : undefined}
      />
      {error?.field === "form" && <Alert tone="danger" title={error.text} />}
      <Button type="submit" loading={busy} className="w-full">
        {messages.auth.activateSubmit}
      </Button>
    </form>
  );
};
