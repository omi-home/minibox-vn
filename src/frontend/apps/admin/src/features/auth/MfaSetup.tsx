"use client";
import { DeviceMobileIcon, ShieldCheckIcon } from "@phosphor-icons/react";
import { problemCode } from "@minibox/api-clients";
import { Alert, Button, Skeleton, Stepper } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { QRCodeSVG } from "qrcode.react";
import { useCallback, useEffect, useRef, useState } from "react";
import { CodeForm } from "./CodeForm";
import { api, errorText } from "@/shared/api";
import { messages } from "@/shared/messages";

/**
 * Hai bước bật xác thực hai lớp: quét mã QR (hoặc nhập khóa bằng tay) rồi nhập mã 6 số, sau đó xem mã khôi phục.
 * Mở trang là gọi `enroll` một lần; tài khoản đã bật MFA thì về `/mfa`.
 *
 * @returns Bộ bước bật xác thực hai lớp.
 */
export const MfaSetup = () => {
  const router = useRouter();
  const [enrollment, setEnrollment] = useState<{ secret: string; otpauthUri: string }>();
  const [failure, setFailure] = useState<string>();
  const [codes, setCodes] = useState<string[]>();
  const started = useRef(false);

  /** Đã bật MFA (kể cả bật ở tab khác) thì sang trang nhập mã; trả true khi đã chuyển. */
  const leaveIfEnabled = useCallback(
    (error: unknown) => {
      if (problemCode(error) !== "mfa_already_enabled") return false;
      router.replace("/mfa");
      return true;
    },
    [router],
  );

  const enroll = useCallback(async () => {
    setFailure(undefined);
    try {
      const { data, error, response } = await api().POST("/api/auth/mfa/enroll");
      if (data) setEnrollment(data);
      else if (!leaveIfEnabled(error)) setFailure(errorText(error, response));
    } catch {
      setFailure(messages.auth.unavailable);
    }
  }, [leaveIfEnabled]);

  useEffect(() => {
    // StrictMode chạy effect hai lần; ref giữ cho `enroll` chỉ được gọi một lần.
    if (started.current) return;
    started.current = true;
    void enroll();
  }, [enroll]);

  return (
    <div className="space-y-6">
      <Stepper steps={[messages.auth.setupStepScan, messages.auth.setupStepCodes]} current={codes ? 1 : 0} />
      {codes ? (
        <ul aria-label={messages.auth.recoveryCodesLabel} className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-box bg-surface-sunken p-4 text-center font-mono text-sm shadow-inset">
          {codes.map((code) => (
            <li key={code}>{code}</li>
          ))}
        </ul>
      ) : enrollment ? (
        <>
          <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
            <div className="shrink-0 rounded-lg border border-border bg-white p-3 shadow-box-1">
              <QRCodeSVG value={enrollment.otpauthUri} size={144} marginSize={0} title={messages.auth.setupQrTitle} />
            </div>
            <ol className="space-y-3 text-sm">
              <li className="flex gap-2">
                <DeviceMobileIcon aria-hidden className="mt-0.5 size-5 shrink-0 text-primary" />
                {messages.auth.setupOpenApp}
              </li>
              <li className="flex gap-2">
                <ShieldCheckIcon aria-hidden className="mt-0.5 size-5 shrink-0 text-primary" />
                {messages.auth.setupScan}
              </li>
            </ol>
          </div>
          <details className="rounded-box border border-border px-3 py-2 text-sm">
            <summary className="cursor-pointer py-1 font-medium">{messages.auth.setupManualKey}</summary>
            <code className="mt-2 block pb-1 font-mono text-sm break-all">{enrollment.secret.match(/.{1,4}/g)?.join(" ")}</code>
          </details>
          <CodeForm
            submitLabel={messages.auth.setupSubmit}
            allowRecovery={false}
            onDone={() => {}}
            send={async (code) => {
              const { data, error, response } = await api().POST("/api/auth/mfa/confirm", { body: { code } });
              if (data) {
                setCodes(data.recoveryCodes);
                return undefined;
              }
              leaveIfEnabled(error);
              return errorText(error, response);
            }}
          />
        </>
      ) : failure ? (
        <Alert
          tone="danger"
          title={failure}
          action={
            <Button variant="secondary" onClick={() => void enroll()}>
              {messages.error.retry}
            </Button>
          }
        />
      ) : (
        <div role="status" aria-label={messages.auth.setupLoading}>
          <Skeleton className="h-44 w-full" />
        </div>
      )}
    </div>
  );
};
