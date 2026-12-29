"use client";
import { problemCode } from "@minibox/api-clients";
import { Alert, Box, Button, Input, PageHeader } from "@minibox/ui";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { type FormEvent, useRef, useState } from "react";
import { useStepUp } from "@/features/auth/components/StepUpProvider";
import { errorText } from "@/shared/model/errorText";
import { createIdempotencyKeys } from "@/shared/model/idempotencyKey";
import { messages } from "@/shared/model/messages";
import { AssignmentEditor } from "./AssignmentEditor";
import { type Draft, draftErrors, fromDrafts } from "../model/assignments";
import { createStaff } from "../use-cases/createStaff";
import { LinkDialog } from "./LinkDialog";

const text = messages.staffForm;

/** Mã lỗi hiện dưới một ô; mã khác hiện chung cuối form. */
const fieldOfCode: Record<string, "name" | "email"> = {
  display_name_invalid: "name",
  email_invalid: "email",
  email_taken: "email",
};

/**
 * Form thêm nhân viên; tạo xong thì hiện link kích hoạt một lần, đóng link thì sang trang chi tiết.
 *
 * @param props - `roles` là các vai trò để giao, `canAssign` là được giao vai trò (sai thì ẩn phần vai trò).
 * @returns Tiêu đề, form và hộp thoại link khi đã tạo.
 */
export const StaffForm = ({ roles, canAssign }: { roles: { code: string; name: string }[]; canAssign: boolean }) => {
  const router = useRouter();
  const stepUp = useStepUp();
  const [drafts, setDrafts] = useState<Draft[]>([{ role: "", limited: false, farms: "", warehouses: "" }]);
  const [showErrors, setShowErrors] = useState(false);
  const [error, setError] = useState<{ field?: "name" | "email"; text: string }>();
  const [created, setCreated] = useState<{ id: string; name: string; url: string }>();
  const [busy, setBusy] = useState(false);
  const [keys] = useState(createIdempotencyKeys);
  const sending = useRef(false);

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (sending.current) return;
    setShowErrors(true);
    if (canAssign && draftErrors(drafts).some(Boolean)) return;
    const form = new FormData(e.currentTarget);
    const displayName = String(form.get("displayName")).trim();
    const body = {
      displayName,
      email: String(form.get("email")),
      ...(canAssign && { assignments: fromDrafts(drafts) }),
    };
    sending.current = true;
    setBusy(true);
    setError(undefined);
    const key = keys.keyFor(body);
    try {
      const result = await stepUp(() => createStaff(body, key));
      if (result) keys.settle({ ok: !!result.data, code: problemCode(result.error) });
      // Thành công thì bộ khóa đã bỏ khóa cũ: tài khoản đã tạo.
      if (result?.data) {
        setCreated({ id: result.data.id, name: displayName, url: result.data.activationUrl });
        return;
      }
      // `undefined`: người dùng đóng hộp thoại xác thực, giữ nguyên form và khóa.
      if (result) setError({ field: fieldOfCode[problemCode(result.error) ?? ""], text: errorText(result.error, result.response) });
    } catch {
      setError({ text: messages.auth.unavailable });
    }
    sending.current = false;
    setBusy(false);
  };

  return (
    <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader title={messages.staff.add} description={text.description} />
      <form onSubmit={submit} className="grid max-w-3xl gap-6">
        <Box className="space-y-4">
          <h2 className="font-display text-base font-semibold">{text.info}</h2>
          <div className="grid gap-4 sm:grid-cols-2">
            <Input label={text.name} name="displayName" autoComplete="off" required error={error?.field === "name" ? error.text : undefined} />
            <Input
              label={messages.auth.email}
              name="email"
              type="email"
              autoComplete="off"
              required
              hint={text.emailHint}
              error={error?.field === "email" ? error.text : undefined}
            />
          </div>
        </Box>
        {canAssign && (
          <Box className="space-y-4">
            <h2 className="font-display text-base font-semibold">{text.roles}</h2>
            {!drafts.length && <p className="text-sm text-muted">{text.noRoles}</p>}
            <AssignmentEditor value={drafts} onChange={setDrafts} roles={roles} showErrors={showErrors} />
          </Box>
        )}
        {error && !error.field && <Alert tone="danger" title={error.text} />}
        <div className="flex flex-col-reverse gap-3 sm:flex-row sm:justify-end">
          <Button variant="secondary" asChild>
            <Link href="/staff">{text.cancel}</Link>
          </Button>
          <Button type="submit" loading={busy}>
            {text.submit}
          </Button>
        </div>
      </form>
      {created && (
        <LinkDialog
          name={created.name}
          url={created.url}
          fresh
          onClose={() => {
            setCreated(undefined);
            router.replace(`/staff/${created.id}`);
          }}
        />
      )}
    </div>
  );
};
