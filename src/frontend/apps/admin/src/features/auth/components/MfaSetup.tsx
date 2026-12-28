"use client";
import { DeviceMobileIcon, ShieldCheckIcon } from "@phosphor-icons/react";
import { Alert, Button, Skeleton, Stepper } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { QRCodeSVG } from "qrcode.react";
import { useCallback, useEffect, useRef, useState } from "react";
import { confirmMfaSetup } from "../use-cases/confirmMfaSetup";
import { startMfaSetup } from "../use-cases/startMfaSetup";
import { CodeForm } from "./CodeForm";
import { RecoveryCodes } from "./RecoveryCodes";
import { messages } from "@/shared/model/messages";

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

  const enroll = useCallback(async () => {
    setFailure(undefined);
    const result = await startMfaSetup();
    if ("enrollment" in result) setEnrollment(result.enrollment);
    // Đã bật MFA (kể cả bật ở tab khác) thì sang trang nhập mã.
    else if ("alreadyEnabled" in result) router.replace("/mfa");
    else setFailure(result.failure);
  }, [router]);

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
        <RecoveryCodes codes={codes} />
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
              const result = await confirmMfaSetup(code);
              if ("codes" in result) {
                setCodes(result.codes);
                return undefined;
              }
              if (result.alreadyEnabled) router.replace("/mfa");
              return result.failure;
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
