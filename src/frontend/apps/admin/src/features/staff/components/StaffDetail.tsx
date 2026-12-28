import { Alert, Button, EmptyState, formatDateTime, PageHeader } from "@minibox/ui";
import Link from "next/link";
import type { ReactNode } from "react";
import { actionLabel } from "@/features/audit/model/actions";
import { Card } from "@/shared/components/Card";
import { DetailRow } from "@/shared/components/DetailRow";
import { messages } from "@/shared/model/messages";
import { scopeText } from "@/shared/model/scopeText";
import { MfaBadge, StatusBadge } from "./StaffBadges";
import type { StaffRow } from "./StaffList";

/** Phần của một nhân viên (`GET /api/staff/{id}`) mà trang chi tiết dùng. */
export type StaffProfile = Omit<StaffRow, "assignments"> & {
  /** Version tài khoản; gửi lại khi sửa phân công để phát hiện người khác vừa sửa. */
  version: number;
  assignments: { roleCode: string; roleName: string; farms: string[]; warehouses: string[] }[];
};

/** Phần của một dòng nhật ký (`GET /api/audit`) mà trang chi tiết dùng. */
export type StaffActivity = { id: string; at: string; action: string; actorName?: string };

const text = messages.staffDetail;
const recentCount = 5;
const page = "flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8";
const list = "divide-y divide-border";
const item = "flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-3 text-sm first:pt-0 last:pb-0";

const time = (at: string) => formatDateTime(at, { locale: "vi" });

/**
 * Chi tiết một nhân viên: vai trò và phạm vi, hoạt động gần đây, tài khoản.
 *
 * @param props - `staff` vắng mặt là không tìm thấy; `activity` là nhật ký mới nhất trước, vắng mặt khi không được xem;
 *   `rolesAction` là nút sửa phân công, hiện ở đầu thẻ vai trò; `children` là các thao tác tài khoản.
 * @returns Trang chi tiết, hoặc thông báo không tìm thấy.
 */
export const StaffDetail = ({
  staff,
  activity,
  rolesAction,
  children,
}: {
  staff?: StaffProfile;
  activity?: StaffActivity[];
  rolesAction?: ReactNode;
  children?: ReactNode;
}) => {
  if (!staff) {
    return (
      <div className={page}>
        <EmptyState
          title={text.notFound}
          action={
            <Button asChild>
              <Link href="/staff">{text.backToList}</Link>
            </Button>
          }
        />
      </div>
    );
  }
  return (
    <div className={page}>
      <PageHeader title={staff.displayName} description={staff.email} />
      {staff.status === "pending" && (
        <Alert tone="info" title={text.pendingTitle}>
          {text.pendingBody}
        </Alert>
      )}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <div className="grid gap-6">
          <Card title={text.roles} action={rolesAction}>
            {staff.assignments.length ? (
              <ul className={list}>
                {staff.assignments.map((a) => {
                  const scoped = a.farms.length + a.warehouses.length > 0;
                  return (
                    <li key={a.roleCode} className={item}>
                      <Link className="font-semibold text-primary underline-offset-4 hover:underline" href={`/roles/${a.roleCode}`}>
                        {a.roleName}
                      </Link>
                      <span className={scoped ? "font-mono text-muted" : "text-muted"}>{scopeText(a)}</span>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <p className="text-sm text-muted">{text.noRoles}</p>
            )}
          </Card>
          {activity && (
            <Card title={text.activity}>
              {activity.length ? (
                <ul className={list}>
                  {activity.slice(0, recentCount).map((a) => (
                    <li key={a.id} className={item}>
                      <span>
                        <span className="font-medium">{actionLabel(a.action)}</span>
                        {a.actorName && a.actorName !== staff.displayName && <span className="text-muted">{text.by(a.actorName)}</span>}
                      </span>
                      <span className="text-muted">{time(a.at)}</span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-sm text-muted">{text.noActivity}</p>
              )}
            </Card>
          )}
        </div>
        <Card title={text.account}>
          <dl className="space-y-3">
            <DetailRow term={messages.staff.statusLabel}>
              <StatusBadge status={staff.status} />
            </DetailRow>
            <DetailRow term={text.mfa}>
              <MfaBadge enabled={staff.mfaEnabled} />
            </DetailRow>
            <DetailRow term={messages.staff.columns.lastSignIn}>{staff.lastSignInAt ? time(staff.lastSignInAt) : messages.staff.neverSignedIn}</DetailRow>
          </dl>
          {children && <div className="space-y-3 border-t border-border pt-4">{children}</div>}
        </Card>
      </div>
    </div>
  );
};
