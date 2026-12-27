"use client";
import { problemCode } from "@minibox/api-clients";
import { Button, PasswordInput, toast } from "@minibox/ui";
import { type FormEvent, useState } from "react";
import { api, errorText } from "@/shared/api";
import { messages } from "@/shared/messages";

const text = messages.profile;

/** Mã lỗi mật khẩu mới của BFF và câu hiện dưới ô `Mật khẩu mới`. */
const newPasswordErrors: Record<string, string> = {
  password_too_short: messages.errors.password_too_short,
  password_too_long: messages.errors.password_too_long,
  password_too_common: messages.errors.password_too_common,
};

/**
 * Form đổi mật khẩu của chính người dùng. Hai mật khẩu mới lệch nhau thì báo ở ô nhập lại và không gửi;
 * mật khẩu hiện tại sai thì báo ở ô đó; mật khẩu mới không đạt chính sách thì báo ở ô mật khẩu mới;
 * lỗi khác hoặc mất mạng hiện bằng toast; thành công thì xóa form và báo bằng toast.
 *
 * @returns Form đổi mật khẩu.
 */
export const PasswordForm = () => {
  const [error, setError] = useState<{ field: "current" | "next" | "again"; text: string }>();
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    const currentPassword = String(data.get("current"));
    const newPassword = String(data.get("next"));
    if (newPassword !== data.get("again")) {
      setError({ field: "again", text: messages.auth.mismatch });
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const { error: failure, response } = await api().POST("/api/me/password", { body: { currentPassword, newPassword } });
      const code = problemCode(failure);
      if (code === "current_password_invalid") setError({ field: "current", text: messages.errors.current_password_invalid });
      else if (code && newPasswordErrors[code]) setError({ field: "next", text: newPasswordErrors[code] });
      else if (failure) toast({ tone: "danger", title: errorText(failure, response) });
      else {
        form.reset();
        toast({ title: text.changedTitle, description: text.changedDescription });
      }
    } catch {
      toast({ tone: "danger", title: messages.auth.unavailable });
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      <PasswordInput
        label={text.currentPassword}
        name="current"
        autoComplete="current-password"
        required
        error={error?.field === "current" ? error.text : undefined}
      />
      <PasswordInput
        label={text.newPassword}
        name="next"
        autoComplete="new-password"
        required
        hint={messages.auth.newPasswordHint}
        error={error?.field === "next" ? error.text : undefined}
      />
      <PasswordInput
        label={text.confirmPassword}
        name="again"
        autoComplete="new-password"
        required
        error={error?.field === "again" ? error.text : undefined}
      />
      <div className="flex justify-end">
        <Button type="submit" loading={busy}>
          {text.submit}
        </Button>
      </div>
    </form>
  );
};
