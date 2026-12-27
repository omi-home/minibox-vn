"use client";
import { DownloadSimpleIcon } from "@phosphor-icons/react";
import { Alert, Button, Checkbox } from "@minibox/ui";
import { useState } from "react";
import { CopyButton } from "@/shared/components/CopyButton";
import { messages } from "@/shared/model/messages";
import { navigateFullPage } from "@/shared/use-cases/navigate";

const FILE_NAME = "minibox-ma-khoi-phuc.txt";

/**
 * Mã khôi phục sau khi bật hai lớp: hiện, chép, tải về; vào trang quản trị chỉ khi đã tick đã lưu.
 * Mã chỉ nằm trong state của trang, không lưu ở đâu khác.
 *
 * @param props - `codes`: các mã khôi phục vừa được cấp.
 * @returns Danh sách mã và nút đi tiếp.
 */
export const RecoveryCodes = ({ codes }: { codes: string[] }) => {
  const [saved, setSaved] = useState(false);
  const text = codes.join("\n");

  return (
    <>
      <Alert tone="warning" title={messages.auth.recoveryWarningTitle}>
        {messages.auth.recoveryWarningBody}
      </Alert>
      <ul aria-label={messages.auth.recoveryCodesLabel} className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-box bg-surface-sunken p-4 text-center font-mono text-sm shadow-inset">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="grid gap-3 sm:grid-cols-2">
        <CopyButton text={text} label={messages.auth.copyCodes} />
        <Button variant="secondary" asChild>
          <a href={`data:text/plain;charset=utf-8,${encodeURIComponent(text)}`} download={FILE_NAME}>
            <DownloadSimpleIcon aria-hidden />
            {messages.auth.downloadCodes}
          </a>
        </Button>
      </div>
      <Checkbox label={messages.auth.codesSaved} checked={saved} onCheckedChange={(v) => setSaved(v === true)} />
      <Button className="w-full" disabled={!saved} onClick={() => navigateFullPage("/")}>
        {messages.auth.enterAdmin}
      </Button>
    </>
  );
};
