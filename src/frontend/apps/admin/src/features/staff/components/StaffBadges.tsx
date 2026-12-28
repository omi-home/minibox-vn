import { CheckCircleIcon, ClockIcon, LockKeyIcon, ShieldCheckIcon, ShieldWarningIcon } from "@phosphor-icons/react/ssr";
import { Badge, type BadgeProps } from "@minibox/ui";
import type { ReactNode } from "react";
import { messages } from "@/shared/model/messages";

/** Trạng thái tài khoản nhân viên. */
export type StaffStatus = "pending" | "active" | "locked";

const statusStyles: Record<StaffStatus, { tone: BadgeProps["tone"]; icon: ReactNode }> = {
  active: { tone: "success", icon: <CheckCircleIcon /> },
  pending: { tone: "warning", icon: <ClockIcon /> },
  locked: { tone: "danger", icon: <LockKeyIcon /> },
};

/**
 * Nhãn trạng thái tài khoản.
 *
 * @param props - `status` là trạng thái tài khoản.
 * @returns Nhãn có màu và biểu tượng.
 */
export const StatusBadge = ({ status }: { status: StaffStatus }) => (
  <Badge {...statusStyles[status]}>{messages.staff.status[status]}</Badge>
);

/**
 * Nhãn xác thực hai lớp.
 *
 * @param props - `enabled` là tài khoản đã bật hai lớp.
 * @returns Nhãn `Đã bật` hoặc `Chưa bật`.
 */
export const MfaBadge = ({ enabled }: { enabled: boolean }) =>
  enabled ? (
    <Badge tone="success" icon={<ShieldCheckIcon />}>
      {messages.staff.mfaOn}
    </Badge>
  ) : (
    <Badge icon={<ShieldWarningIcon />}>{messages.staff.mfaOff}</Badge>
  );
