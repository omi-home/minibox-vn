"use client";
import { Button, Input } from "@minibox/ui";
import { type FormEvent, useRef, useState } from "react";
import { messages } from "@/shared/model/messages";

/** Lớp hiển thị của ô mã trong prototype (chiều cao lớn, chữ cách đều). */
const codeCls = "h-14 text-center font-mono text-2xl tracking-[0.3em] placeholder:tracking-[0.3em] placeholder:text-muted/50";

/**
 * Form nhập mã hai lớp dùng được cho màn nhập mã sau đăng nhập, màn bật hai lớp và hộp thoại xác thực lại.
 * Chỉ một lần gửi tại một thời điểm; mã sai thì hiện lỗi dưới ô, xóa ô và đưa focus về ô.
 *
 * @param props - `send` gửi mã đã bỏ khoảng trắng và trả câu lỗi (không có lỗi thì trả `undefined`); `onDone` chạy khi `send` không báo lỗi; `submitLabel` là nhãn nút gửi; `allowRecovery` cho đổi sang nhập mã khôi phục, mặc định true.
 * @returns Form nhập mã.
 */
export const CodeForm = ({
  send,
  onDone,
  submitLabel,
  allowRecovery = true,
}: {
  send: (code: string) => Promise<string | undefined>;
  onDone: () => void;
  submitLabel: string;
  allowRecovery?: boolean;
}) => {
  const [mode, setMode] = useState<"totp" | "recovery">("totp");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const codeInput = useRef<HTMLInputElement>(null);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    e.stopPropagation();
    if (sending.current) return;
    const code = String(new FormData(e.currentTarget).get("code")).replace(/\s/g, "");
    if (mode === "totp" && !/^\d{6}$/.test(code)) {
      setError(messages.auth.codeInvalidFormat);
      return;
    }
    if (mode === "recovery" && code.replace(/-/g, "").length < 8) {
      setError(messages.auth.recoveryInvalidFormat);
      return;
    }
    sending.current = true;
    setBusy(true);
    setError(undefined);
    let failure: string | undefined;
    try {
      failure = await send(code);
    } catch {
      failure = messages.auth.unavailable;
    }
    if (failure === undefined) {
      onDone();
      return;
    }
    sending.current = false;
    setBusy(false);
    setError(failure);
    if (codeInput.current) {
      codeInput.current.value = "";
      codeInput.current.focus();
    }
  };

  return (
    <form onSubmit={submit} className="space-y-5" noValidate>
      {mode === "totp" ? (
        <Input
          key="totp"
          ref={codeInput}
          label={messages.auth.codeLabel}
          name="code"
          hint={messages.auth.codeHint}
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="000000"
          maxLength={7}
          autoFocus
          required
          error={error}
          className={codeCls}
        />
      ) : (
        <Input
          key="recovery"
          ref={codeInput}
          label={messages.auth.recoveryLabel}
          name="code"
          hint={messages.auth.recoveryHint}
          autoComplete="off"
          autoFocus
          required
          error={error}
          className="h-14 font-mono text-lg"
        />
      )}
      <Button type="submit" loading={busy} className="w-full">
        {submitLabel}
      </Button>
      {allowRecovery && (
        <Button
          variant="ghost"
          className="w-full"
          disabled={busy}
          onClick={() => {
            setMode((m) => (m === "totp" ? "recovery" : "totp"));
            setError(undefined);
          }}
        >
          {mode === "totp" ? messages.auth.useRecovery : messages.auth.useAppCode}
        </Button>
      )}
    </form>
  );
};
