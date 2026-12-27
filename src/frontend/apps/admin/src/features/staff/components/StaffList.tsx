"use client";
import { PlusIcon } from "@phosphor-icons/react";
import { Box, Button, DataTable, foldVietnamese, formatDateTime, Input, PageHeader, Select } from "@minibox/ui";
import Link from "next/link";
import { useState } from "react";
import { messages } from "@/shared/model/messages";
import { MfaBadge, type StaffStatus, StatusBadge } from "./StaffBadges";

/** Phần của một nhân viên (`GET /api/staff`) mà danh sách dùng. */
export type StaffRow = {
  id: string;
  displayName: string;
  email: string;
  status: StaffStatus;
  mfaEnabled: boolean;
  lastSignInAt?: string;
  assignments: { roleCode: string; roleName: string }[];
};

const text = messages.staff;

/**
 * Danh sách nhân viên, lọc tại trình duyệt theo tên hoặc email (không phân biệt dấu), trạng thái và vai trò.
 *
 * @param props - `staff` là mọi nhân viên, `roles` là các vai trò để lọc, `canCreate` là được thêm nhân viên.
 * @returns Tiêu đề, bộ lọc và bảng.
 */
export const StaffList = ({ staff, roles, canCreate }: { staff: StaffRow[]; roles: { code: string; name: string }[]; canCreate: boolean }) => {
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState("");
  const [role, setRole] = useState("");
  const needle = foldVietnamese(query);
  const rows = staff.filter(
    (s) =>
      (!status || s.status === status) &&
      (!role || s.assignments.some((a) => a.roleCode === role)) &&
      foldVietnamese(`${s.displayName} ${s.email}`).includes(needle),
  );
  return (
    <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader
        title={text.title}
        description={text.count(staff.length)}
        action={
          canCreate && (
            <Button asChild>
              <Link href="/staff/new">
                <PlusIcon aria-hidden />
                {text.add}
              </Link>
            </Button>
          )
        }
      />
      <Box className="grid gap-4 sm:grid-cols-3">
        <Input label={text.search} type="search" value={query} onChange={(e) => setQuery(e.target.value)} />
        <Select label={text.statusLabel} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">{text.allStatuses}</option>
          {Object.entries(text.status).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        <Select label={text.roleLabel} value={role} onChange={(e) => setRole(e.target.value)}>
          <option value="">{text.allRoles}</option>
          {roles.map((r) => (
            <option key={r.code} value={r.code}>
              {r.name}
            </option>
          ))}
        </Select>
      </Box>
      <DataTable
        caption={text.caption}
        rows={rows}
        rowKey={(r) => r.id}
        empty={text.noMatch}
        columns={[
          {
            header: text.columns.staff,
            cell: (r) => (
              <span className="block py-2">
                <Link className="font-semibold text-primary underline-offset-4 hover:underline" href={`/staff/${r.id}`}>
                  {r.displayName}
                </Link>
                <span className="block text-xs font-normal break-all text-muted">{r.email}</span>
              </span>
            ),
          },
          {
            header: text.roleLabel,
            cell: (r) => (r.assignments.length ? r.assignments.map((a) => a.roleName).join(", ") : <span className="text-muted">{text.noRole}</span>),
          },
          { header: text.statusLabel, cell: (r) => <StatusBadge status={r.status} /> },
          { header: text.columns.mfa, cell: (r) => <MfaBadge enabled={r.mfaEnabled} /> },
          {
            header: text.columns.lastSignIn,
            cell: (r) => <span className="whitespace-nowrap">{r.lastSignInAt ? formatDateTime(r.lastSignInAt, { locale: "vi" }) : text.neverSignedIn}</span>,
          },
        ]}
      />
    </div>
  );
};
