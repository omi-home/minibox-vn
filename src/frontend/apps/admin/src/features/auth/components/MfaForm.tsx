"use client";
import { useRouter } from "next/navigation";
import { verifyMfa } from "../use-cases/verifyMfa";
import { CodeForm } from "./CodeForm";
import { messages } from "@/shared/model/messages";

/**
 * Form nhập mã xác thực hai lớp sau đăng nhập; đúng thì vào trang chủ.
 *
 * @returns Form nhập mã.
 */
export const MfaForm = () => {
  const router = useRouter();
  return (
    <>
      <CodeForm
        submitLabel={messages.auth.verifySubmit}
        onDone={() => {
          router.replace("/");
          router.refresh();
        }}
        send={verifyMfa}
      />
      <p className="text-center text-sm text-muted">{messages.auth.mfaLostHint}</p>
    </>
  );
};
