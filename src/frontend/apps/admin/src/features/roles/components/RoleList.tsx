"use client";
import { DataTable, PageHeader } from "@minibox/ui";
import Link from "next/link";
import { messages } from "@/shared/model/messages";
import { permissionGroups } from "../model/permissions";

/** Phần của một vai trò (`GET /api/roles`) mà danh sách dùng. */
export type RoleRow = {
  code: string;
  name: string;
  description: string;
  permissions: string[];
  holderCount: number;
};

const text = messages.roles;
const totalPermissions = permissionGroups.reduce((sum, g) => sum + g.items.length, 0);

/**
 * Danh sách vai trò: tên và mô tả (dẫn tới `/roles/<mã>`), số quyền đã có trên tổng quyền, số người đang giữ.
 *
 * @param props - `roles` là mọi vai trò theo thứ tự của server.
 * @returns Tiêu đề và bảng vai trò.
 */
export const RoleList = ({ roles }: { roles: RoleRow[] }) => (
  <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
    <PageHeader title={text.title} description={text.description} />
    <DataTable
      caption={text.caption}
      rows={roles}
      rowKey={(r) => r.code}
      columns={[
        {
          header: text.columns.role,
          cell: (r) => (
            <span className="block py-2">
              <Link className="font-semibold text-primary underline-offset-4 hover:underline" href={`/roles/${r.code}`}>
                {r.name}
              </Link>
              <span className="block text-xs font-normal text-muted">{r.description}</span>
            </span>
          ),
        },
        {
          header: text.columns.permissions,
          cell: (r) => (r.permissions.length ? text.permissionCount(r.permissions.length, totalPermissions) : <span className="text-muted">{text.noPermission}</span>),
        },
        {
          header: text.columns.holders,
          cell: (r) => (r.holderCount ? text.holderCount(r.holderCount) : <span className="text-muted">{text.noHolder}</span>),
        },
      ]}
    />
  </div>
);
