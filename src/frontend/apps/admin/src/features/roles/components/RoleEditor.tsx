"use client";
import { problemCode } from "@minibox/api-clients";
import { Alert, Badge, Box, Button, Checkbox, PageHeader, toast } from "@minibox/ui";
import { ShieldCheckIcon } from "@phosphor-icons/react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { useStepUp } from "@/features/auth/components/StepUpProvider";
import { Card } from "@/shared/components/Card";
import { errorText } from "@/shared/model/errorText";
import { createIdempotencyKeys } from "@/shared/model/idempotencyKey";
import { messages } from "@/shared/model/messages";
import { scopeText } from "@/shared/model/scopeText";
import { permissionGroups } from "../model/permissions";
import { changeRolePermissions } from "../use-cases/changeRolePermissions";
import type { RoleRow } from "./RoleList";

/** Phần của một vai trò (`GET /api/roles/{code}`) mà trang sửa quyền dùng. */
export type RoleDetail = RoleRow & {
  limitation: string;
  /** Version vai trò; gửi lại khi lưu để phát hiện người khác vừa sửa. */
  version: number;
  holders: { id: string; displayName: string; farms: string[]; warehouses: string[] }[];
};

const text = messages.roleEditor;

/**
 * Sửa quyền của một vai trò và xem người đang giữ. Có thay đổi thì hiện thanh lưu; lưu gửi `version` đã đọc qua
 * {@link useStepUp}. `conflict` báo có người vừa sửa kèm nút tải lại; lỗi khác hiện bằng toast.
 * Bản nháp chỉ khởi tạo một lần: nơi dùng đặt `key` theo `version` để bắt đầu lại khi có dữ liệu mới.
 *
 * @param props - `role` là vai trò đang xem; `canEdit` là người dùng có quyền sửa. Vai trò `owner` luôn khóa.
 * @returns Tiêu đề, các nhóm quyền, người đang giữ và thanh lưu.
 */
export const RoleEditor = ({ role, canEdit }: { role: RoleDetail; canEdit: boolean }) => {
  const router = useRouter();
  const stepUp = useStepUp();
  const [draft, setDraft] = useState(role.permissions);
  /** Tập quyền vừa lưu, làm mốc so sánh trong lúc dữ liệu mới chưa tải xong. */
  const [saved, setSaved] = useState<string[]>();
  const [conflict, setConflict] = useState(false);
  const [busy, setBusy] = useState(false);
  const [keys] = useState(createIdempotencyKeys);
  const sending = useRef(false);

  const owner = role.code === "owner";
  const locked = owner || !canEdit;
  const base = saved ?? role.permissions;
  const added = draft.filter((code) => !base.includes(code));
  const removed = base.filter((code) => !draft.includes(code));
  const changes = [added.length && text.added(added.length), removed.length && text.removed(removed.length)].filter(Boolean).join(", ");

  const change = (next: string[]) => {
    setDraft(next);
    setConflict(false);
  };

  /** Lưu tập quyền; lần bấm trong lúc đang chờ bị bỏ qua, đóng hộp thoại xác thực thì giữ nguyên bản nháp. */
  const save = async () => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setConflict(false);
    const body = { version: role.version, permissions: draft };
    const key = keys.keyFor(body);
    try {
      const result = await stepUp(() => changeRolePermissions(role.code, body, key));
      if (result) keys.settle({ ok: result.response.ok, code: problemCode(result.error) });
      if (!result) return;
      if (!result.response.ok) {
        if (problemCode(result.error) === "conflict") setConflict(true);
        else toast({ tone: "danger", title: errorText(result.error, result.response) });
        return;
      }
      toast({ title: text.saved(role.name), description: text.savedDescription });
      setSaved(draft);
      router.refresh();
    } catch {
      toast({ tone: "danger", title: messages.auth.unavailable });
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  return (
    <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader title={role.name} description={`${role.description}. ${role.limitation}`} />
      {owner && (
        <Alert tone="info" title={text.ownerTitle}>
          {text.ownerBody}
        </Alert>
      )}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <div className="grid gap-6">
          {permissionGroups.map((g) => (
            <Card key={g.group} title={g.group}>
              <div className="space-y-4">
                {g.items.map((p) => (
                  <Checkbox
                    key={p.code}
                    disabled={locked || busy}
                    checked={draft.includes(p.code)}
                    onCheckedChange={(on) => change(on === true ? [...draft, p.code] : draft.filter((code) => code !== p.code))}
                    label={
                      <span className="inline-flex flex-wrap items-center gap-2">
                        {p.label}
                        {p.sensitive && (
                          <Badge tone="warning" icon={<ShieldCheckIcon />}>
                            {text.sensitive}
                          </Badge>
                        )}
                      </span>
                    }
                    hint={
                      <>
                        {p.hint} <span className="font-mono text-xs">{p.code}</span>
                      </>
                    }
                  />
                ))}
              </div>
            </Card>
          ))}
        </div>
        <Card title={text.holders(role.holderCount)}>
          {role.holders.length ? (
            <ul className="divide-y divide-border">
              {role.holders.map((h) => (
                <li key={h.id} className="flex flex-wrap justify-between gap-2 py-3 text-sm first:pt-0 last:pb-0">
                  <Link className="font-semibold text-primary underline-offset-4 hover:underline" href={`/staff/${h.id}`}>
                    {h.displayName}
                  </Link>
                  <span className="text-muted">{scopeText(h)}</span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted">{text.noHolders}</p>
          )}
        </Card>
      </div>
      {changes && (
        // Mobile: nằm trên thanh tab dưới của khung admin.
        <div className="sticky bottom-[calc(5rem+env(safe-area-inset-bottom))] z-sticky sm:bottom-4">
          <Box depth={3} className="flex flex-col gap-3">
            {conflict && (
              <Alert
                tone="danger"
                title={text.conflictTitle}
                action={
                  <Button variant="secondary" onClick={() => router.refresh()}>
                    {text.reload}
                  </Button>
                }
              >
                {text.conflictBody}
              </Alert>
            )}
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <p role="status" className="text-sm">
                <span className="font-semibold">{text.unsaved}</span> {changes}. {text.affected(role.holderCount)}
              </p>
              <div className="grid grid-cols-2 gap-2 sm:flex">
                <Button variant="secondary" disabled={busy} onClick={() => change(base)}>
                  {text.discard}
                </Button>
                <Button loading={busy} onClick={save}>
                  {text.save}
                </Button>
              </div>
            </div>
          </Box>
        </div>
      )}
    </div>
  );
};
