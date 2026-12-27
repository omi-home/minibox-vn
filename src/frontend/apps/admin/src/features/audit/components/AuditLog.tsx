"use client";
import { Box, Combobox, DataTable, DateRangePicker, formatDateTime, PageHeader, Pagination, Select, Sheet, SheetContent } from "@minibox/ui";
import { useRouter } from "next/navigation";
import { type ReactNode, useState } from "react";
import { messages } from "@/shared/model/messages";
import { actionLabel, valueLabel } from "../model/actions";

/** Một dòng nhật ký (`GET /api/audit`). */
export type AuditRow = {
  id: string;
  at: string;
  actorName?: string;
  action: string;
  targetName: string;
  before: string[];
  after: string[];
};

/** Bộ lọc đang có trên URL; `from`, `to` là ngày `yyyy-mm-dd` theo giờ Việt Nam, tính cả hai đầu. */
export type AuditFilter = {
  page?: number;
  action?: string;
  actorId?: string;
  from?: string;
  to?: string;
};

const text = messages.audit;

const time = (at: string) => formatDateTime(at, { locale: "vi" });
const actor = (row: AuditRow) => row.actorName ?? text.unknownActor;

// Lịch làm việc với ngày theo giờ máy, nên đổi qua lại bằng các phần ngày, không qua UTC.
const toDate = (day: string) => new Date(`${day}T00:00:00`);
const toDay = (date: Date) => [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((n) => String(n).padStart(2, "0")).join("-");

const Row = ({ term, children }: { term: string; children: ReactNode }) => (
  <div className="grid gap-1 sm:grid-cols-[11rem_1fr] sm:items-center">
    <dt className="text-sm text-muted">{term}</dt>
    <dd className="text-sm font-medium break-words">{children}</dd>
  </div>
);

const Values = ({ title, values, other, mark, tone }: { title: string; values: string[]; other: string[]; mark: string; tone: string }) => (
  <div className="space-y-2">
    <h3 className="text-sm font-semibold">{title}</h3>
    {values.length ? (
      <ul className="space-y-1.5">
        {values.map((value) => {
          const changed = !other.includes(value);
          return (
            <li key={value} className={`rounded-box px-3 py-2 text-sm ${changed ? tone : "bg-surface-sunken"}`}>
              {changed && <span className="mr-2 font-semibold">{mark}</span>}
              {valueLabel(value)}
            </li>
          );
        })}
      </ul>
    ) : (
      <p className="text-sm text-muted">{text.noValue}</p>
    )}
  </div>
);

const Diff = ({ before, after }: AuditRow) =>
  before.length || after.length ? (
    <div className="space-y-4">
      <Values title={text.before} values={before} other={after} mark={text.removed} tone="bg-danger-soft text-danger" />
      <Values title={text.after} values={after} other={before} mark={text.added} tone="bg-success-soft text-success" />
    </div>
  ) : (
    <p className="text-sm text-muted">{text.noChange}</p>
  );

/**
 * Nhật ký chỉ xem: bộ lọc và trang nằm trên URL (đổi bộ lọc thì về trang 1), bấm thao tác để xem trước và sau.
 *
 * @param props - `page` là một trang nhật ký đã lọc, `people` là nhân viên để lọc người thực hiện (vắng mặt thì ẩn ô lọc),
 *   `filter` là bộ lọc đọc từ URL.
 * @returns Tiêu đề, bộ lọc, bảng, phân trang và sheet chi tiết.
 */
export const AuditLog = ({
  page,
  people,
  filter,
}: {
  page: { items: AuditRow[]; total: number; pageSize: number };
  people?: { id: string; displayName: string; email: string }[];
  filter: AuditFilter;
}) => {
  const router = useRouter();
  const [selected, setSelected] = useState<AuditRow>();
  const pageCount = Math.ceil(page.total / page.pageSize);
  const go = ({ page: number, action, actorId, from, to }: AuditFilter) => {
    const entries = Object.entries({ page: number && number > 1 ? String(number) : "", action, actorId, from, to });
    const query = new URLSearchParams(entries.filter((e): e is [string, string] => !!e[1])).toString();
    router.push(query ? `/audit?${query}` : "/audit");
  };
  const change = (next: AuditFilter) => go({ ...filter, ...next, page: 1 });
  return (
    <div className="flex w-full flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader title={text.title} description={text.description} />
      <Box className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {people && (
          <Combobox
            label={text.actor}
            placeholder={text.allActors}
            value={filter.actorId ?? null}
            onChange={(id) => change({ actorId: id ?? undefined })}
            options={people.map((p) => ({ value: p.id, label: p.displayName, description: p.email }))}
          />
        )}
        <Select label={text.action} value={filter.action ?? ""} onChange={(e) => change({ action: e.target.value })}>
          <option value="">{text.allActions}</option>
          {Object.entries(text.actions).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        <DateRangePicker
          label={text.period}
          value={filter.from && filter.to ? { from: toDate(filter.from), to: toDate(filter.to) } : null}
          onChange={(range) => change({ from: range?.from && toDay(range.from), to: range?.to && toDay(range.to) })}
        />
      </Box>
      <DataTable
        caption={text.caption}
        rows={page.items}
        rowKey={(r) => r.id}
        empty={text.noMatch}
        columns={[
          {
            header: text.action,
            cell: (r) => (
              <button type="button" className="cursor-pointer text-left font-semibold text-primary underline-offset-4 hover:underline" onClick={() => setSelected(r)}>
                {actionLabel(r.action)}
              </button>
            ),
          },
          { header: text.target, cell: (r) => <span className="break-all">{r.targetName}</span> },
          { header: text.actor, cell: actor },
          { header: text.time, cell: (r) => <span className="whitespace-nowrap">{time(r.at)}</span> },
        ]}
      />
      {pageCount > 1 && <Pagination page={filter.page ?? 1} pageCount={pageCount} onPageChange={(number) => go({ ...filter, page: number })} />}
      <Sheet open={!!selected} onOpenChange={(open) => !open && setSelected(undefined)}>
        {selected && (
          <SheetContent title={actionLabel(selected.action)} description={time(selected.at)}>
            <dl className="space-y-3">
              <Row term={text.actor}>{actor(selected)}</Row>
              <Row term={text.target}>{selected.targetName}</Row>
            </dl>
            <Diff {...selected} />
          </SheetContent>
        )}
      </Sheet>
    </div>
  );
};
