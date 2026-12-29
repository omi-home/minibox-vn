"use client";
import { ArrowsClockwiseIcon, LockKeyIcon, LockKeyOpenIcon } from "@phosphor-icons/react/ssr";
import { problemCode } from "@minibox/api-clients";
import { Button, ConfirmDialog, toast } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { useRef, useState } from "react";
import { useStepUp } from "@/features/auth/components/StepUpProvider";
import { errorText } from "@/shared/model/errorText";
import { createIdempotencyKeys } from "@/shared/model/idempotencyKey";
import { messages } from "@/shared/model/messages";
import { lockStaff } from "../use-cases/lockStaff";
import { reissueActivationLink } from "../use-cases/reissueActivationLink";
import { unlockStaff } from "../use-cases/unlockStaff";
import { LinkDialog } from "./LinkDialog";
import type { StaffProfile } from "./StaffDetail";

const text = messages.staffActions;

/** Kết quả tối thiểu của một lệnh gọi API: có `error` khi lỗi. */
type Outcome = { response: Response; error?: unknown };

/**
 * Các thao tác tài khoản của một nhân viên: khóa, mở khóa và cấp lại link kích hoạt.
 * Mọi lệnh đi qua `useStepUp`; lỗi hiện bằng toast, thành công thì tải lại dữ liệu trang.
 *
 * @param props - `staff` là nhân viên đang xem, kèm `lastActiveOwner` để ẩn thao tác khi là chủ shop cuối cùng.
 * @returns Các nút thao tác và hộp thoại link khi vừa cấp lại.
 */
export const StaffActions = ({ staff }: { staff: Pick<StaffProfile, "id" | "displayName" | "status"> & { lastActiveOwner: boolean } }) => {
  const router = useRouter();
  const stepUp = useStepUp();
  const [link, setLink] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [keys] = useState(createIdempotencyKeys);
  const sending = useRef(false);

  /**
   * Chạy một thao tác tại một thời điểm: lần bấm trong lúc đang chờ bị bỏ qua. Nhả trạng thái khi xong, kể cả lỗi hay đóng hộp thoại.
   *
   * @param action - Thao tác cần chạy.
   */
  const once = async (action: () => Promise<void>) => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    try {
      await action();
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };

  /**
   * Gửi một lệnh qua `useStepUp`. Lỗi thì settle khóa rồi toast và trả `undefined`; người dùng đóng hộp thoại xác thực thì
   * trả `undefined` không báo gì và giữ khóa. Thành công (`ok`) hoặc mã `idempotency_result_withheld`/`idempotency_key_reused`
   * thì bỏ khóa qua {@link createIdempotencyKeys.settle}; lỗi khác giữ khóa.
   *
   * @param send - Lệnh gọi API.
   * @returns Kết quả thành công, hoặc `undefined`.
   */
  const call = async <R extends Outcome>(send: () => Promise<R>): Promise<R | undefined> => {
    try {
      const result = await stepUp(send);
      if (!result) return undefined;
      if (!result.response.ok) {
        keys.settle({ ok: false, code: problemCode(result.error) });
        toast({ tone: "danger", title: errorText(result.error, result.response) });
        return undefined;
      }
      keys.settle({ ok: true });
      return result;
    } catch {
      toast({ tone: "danger", title: messages.auth.unavailable });
      return undefined;
    }
  };

  const lock = () =>
    once(async () => {
      const key = keys.keyFor({ action: "lock", id: staff.id });
      const result = await call(() => lockStaff(staff.id, key));
      if (!result) return;
      toast({ title: text.locked(staff.displayName) });
      router.refresh();
    });

  const unlock = () =>
    once(async () => {
      const key = keys.keyFor({ action: "unlock", id: staff.id });
      const result = await call(() => unlockStaff(staff.id, key));
      if (!result) return;
      toast({ title: text.unlocked(staff.displayName) });
      router.refresh();
    });

  const reissue = () =>
    once(async () => {
      const key = keys.keyFor({ action: "activationLink", id: staff.id });
      const result = await call(() => reissueActivationLink(staff.id, key));
      if (!result?.data) return;
      setLink(result.data.activationUrl);
      router.refresh();
    });

  if (staff.lastActiveOwner) return <p className="text-sm text-muted">{text.lastOwner}</p>;

  return (
    <>
      {staff.status !== "locked" && (
        <ConfirmDialog
          trigger={
            <Button variant="secondary" className="w-full">
              <ArrowsClockwiseIcon aria-hidden />
              {text.reissue}
            </Button>
          }
          title={text.reissueTitle(staff.displayName)}
          description={staff.status === "pending" ? text.reissuePending : text.reissueActive}
          confirmLabel={text.reissueConfirm}
          onConfirm={reissue}
        />
      )}
      {staff.status === "locked" ? (
        <Button variant="secondary" className="w-full" loading={busy} onClick={unlock}>
          <LockKeyOpenIcon aria-hidden />
          {text.unlock}
        </Button>
      ) : (
        <ConfirmDialog
          tone="danger"
          trigger={
            <Button variant="secondary" className="w-full text-danger">
              <LockKeyIcon aria-hidden />
              {text.lock}
            </Button>
          }
          title={text.lockTitle(staff.displayName)}
          description={text.lockDescription}
          confirmLabel={text.lock}
          onConfirm={lock}
        />
      )}
      {link && <LinkDialog name={staff.displayName} url={link} fresh={false} onClose={() => setLink(undefined)} />}
    </>
  );
};
