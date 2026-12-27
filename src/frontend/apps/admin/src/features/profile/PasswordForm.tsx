"use client";
import { problemCode } from "@minibox/api-clients";
import { Button, PasswordInput, toast } from "@minibox/ui";
import { type FormEvent, useState } from "react";
import { useStepUp } from "@/features/auth/StepUpProvider";
import { api, errorText } from "@/shared/api";
import { messages } from "@/shared/messages";

const text = messages.profile;

/**
 * Form đổi mật khẩu của chính người dùng. Hai mật khẩu mới lệch nhau thì báo ở ô nhập lại và không gửi;
 * mật khẩu hiện tại sai thì báo ở ô đó; lỗi khác hiện bằng toast; thành công thì xóa form và báo bằng toast.
 *
 * @returns Form đổi mật khẩu.
 */
export const PasswordForm = () => {
  const stepUp = useStepUp();
  const [error, setError] = useState<{ field: "current" | "again"; text: string }>();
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
      const result = await stepUp(() => api().POST("/api/me/password", { body: { currentPassword, newPassword } }));
      if (result?.error) {
        if (problemCode(result.error) === "current_password_invalid") setError({ field: "current", text: errorText(result.error) });
        else toast({ tone: "danger", title: errorText(result.error, result.response) });
      } else if (result) {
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
