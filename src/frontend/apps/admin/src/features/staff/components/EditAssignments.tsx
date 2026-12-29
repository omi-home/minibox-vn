"use client";
import { PencilSimpleIcon } from "@phosphor-icons/react";
import { problemCode } from "@minibox/api-clients";
import { Alert, Button, Sheet, SheetContent, SheetTrigger, toast } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { useStepUp } from "@/features/auth/components/StepUpProvider";
import { errorText } from "@/shared/model/errorText";
import { createIdempotencyKeys } from "@/shared/model/idempotencyKey";
import { messages } from "@/shared/model/messages";
import { AssignmentEditor } from "./AssignmentEditor";
import { type Draft, draftErrors, fromDrafts, toDrafts } from "../model/assignments";
import { changeAssignments } from "../use-cases/changeAssignments";
import type { StaffProfile } from "./StaffDetail";

const text = messages.assignmentEdit;

/** Lỗi có khung riêng trong sheet; các lỗi khác hiện bằng toast. */
type SheetAlert = "last_owner" | "conflict";

/**
 * Sheet sửa phân công của một nhân viên. Mở với phân công hiện tại; lưu gửi `version` đã đọc qua {@link useStepUp}.
 * `last_owner` hiện trong sheet; `conflict` báo có người vừa sửa kèm nút tải lại; lỗi khác hiện bằng toast.
 *
 * @param props - `staff` là nhân viên đang xem (gồm `version` và phân công), `roles` là các vai trò để chọn.
 * @returns Nút `Sửa` và sheet sửa phân công.
 */
export const EditAssignments = ({ staff, roles }: { staff: StaffProfile; roles: { code: string; name: string }[] }) => {
  const router = useRouter();
  const stepUp = useStepUp();
  const [open, setOpen] = useState(false);
  const [drafts, setDrafts] = useState<Draft[]>([]);
  const [showErrors, setShowErrors] = useState(false);
  const [alert, setAlert] = useState<SheetAlert>();
  const [busy, setBusy] = useState(false);
  const [keys] = useState(createIdempotencyKeys);
  const sending = useRef(false);

  /**
   * Mở sheet với phân công hiện tại, hoặc đóng sheet. Mỗi lần mở bắt đầu lại từ dữ liệu đã đọc.
   *
   * @param next - Trạng thái mở mới của sheet.
   */
  const toggle = (next: boolean) => {
    if (next) {
      setDrafts(toDrafts(staff.assignments));
      setShowErrors(false);
      setAlert(undefined);
    }
    setOpen(next);
  };

  /**
   * Lưu phân công. Dữ liệu sai thì hiện lỗi và không gửi; lần bấm trong lúc đang chờ bị bỏ qua.
   * Người dùng đóng hộp thoại xác thực thì giữ nguyên sheet, không báo gì.
   */
  const save = async () => {
    if (sending.current) return;
    setShowErrors(true);
    if (draftErrors(drafts).some(Boolean)) return;
    sending.current = true;
    setBusy(true);
    setAlert(undefined);
    const body = { version: staff.version, assignments: fromDrafts(drafts) };
    const key = keys.keyFor(body);
    try {
      const result = await stepUp(() => changeAssignments(staff.id, body, key));
      if (result) keys.settle({ ok: result.response.ok, code: problemCode(result.error) });
      if (!result) return;
      if (!result.response.ok) {
        const code = problemCode(result.error);
        if (code === "last_owner" || code === "conflict") setAlert(code);
        else toast({ tone: "danger", title: errorText(result.error, result.response) });
        return;
      }
      toast({ title: text.saved, description: text.savedDescription });
      setOpen(false);
      router.refresh();
    } catch {
      toast({ tone: "danger", title: messages.auth.unavailable });
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  return (
    <Sheet open={open} onOpenChange={toggle}>
      <SheetTrigger asChild>
        <Button variant="secondary">
          <PencilSimpleIcon aria-hidden />
          {text.edit}
        </Button>
      </SheetTrigger>
      <SheetContent
        title={text.title}
        description={staff.displayName}
        footer={
          <>
            <Button variant="secondary" onClick={() => setOpen(false)}>
              {text.cancel}
            </Button>
            <Button loading={busy} onClick={save}>
              {text.save}
            </Button>
          </>
        }
      >
        {alert === "last_owner" && (
          <Alert tone="danger" title={text.ownerTitle}>
            {text.ownerBody}
          </Alert>
        )}
        {alert === "conflict" && (
          <Alert
            tone="danger"
            title={text.conflictTitle}
            action={
              <Button
                variant="secondary"
                onClick={() => {
                  setOpen(false);
                  router.refresh();
                }}
              >
                {text.reload}
              </Button>
            }
          >
            {text.conflictBody}
          </Alert>
        )}
        <AssignmentEditor
          value={drafts}
          onChange={(next) => {
            setDrafts(next);
            setAlert(undefined);
          }}
          roles={roles}
          showErrors={showErrors}
        />
      </SheetContent>
    </Sheet>
  );
};
