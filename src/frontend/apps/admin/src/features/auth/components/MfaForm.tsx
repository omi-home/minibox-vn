"use client";
import { useRouter } from "next/navigation";
import { CodeForm } from "./CodeForm";
import { api } from "@/shared/api/client";
import { errorText } from "@/shared/model/errorText";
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
        send={async (code) => {
          const { error, response } = await api().POST("/api/auth/mfa/verify", { body: { code } });
          return response.ok ? undefined : errorText(error, response);
        }}
      />
      <p className="text-center text-sm text-muted">{messages.auth.mfaLostHint}</p>
    </>
  );
};
