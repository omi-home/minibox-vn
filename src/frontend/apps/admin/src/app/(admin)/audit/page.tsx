import { redirect } from "next/navigation";
import { AuditLog, type AuditFilter } from "@/features/audit/components/AuditLog";
import { Forbidden } from "@/features/shell/components/Forbidden";
import { can } from "@/shared/model/access";
import { bff } from "@/shared/api/bff";
import { getSession } from "@/shared/use-cases/session";

type Search = Record<string, string | string[] | undefined>;

const param = (value: Search[string], pattern: RegExp) => (typeof value === "string" && pattern.test(value) ? value : undefined);

/** Ngày `yyyy-mm-dd` có thật trên lịch; `2026-02-30` bị loại. */
const day = (value: Search[string]) => {
  const text = param(value, /^20\d\d-\d\d-\d\d$/);
  const time = Date.parse(`${text}T00:00:00Z`);
  return !Number.isNaN(time) && new Date(time).toISOString().startsWith(`${text}`) ? text : undefined;
};

/** Đầu ngày theo giờ Việt Nam (không có giờ mùa hè), lệch `days` ngày. */
const vietnamMidnight = (date: string, days = 0) => `${new Date(Date.parse(`${date}T00:00:00Z`) + days * 864e5).toISOString().slice(0, 10)}T00:00:00+07:00`;

/** Bộ lọc từ URL; tham số sai dạng bị bỏ để URL sửa tay không thành trang lỗi. Khoảng ngày cần đủ hai đầu. */
const filterFrom = (search: Search): AuditFilter => {
  const page = param(search.page, /^[1-9]\d{0,8}$/);
  const from = day(search.from);
  const to = day(search.to);
  return {
    page: page ? Number(page) : undefined,
    action: param(search.action, /^[a-z0-9_-]+$/),
    actorId: param(search.actorId, /^[\da-f]{8}(-[\da-f]{4}){3}-[\da-f]{12}$/i),
    ...(from && to ? { from, to } : {}),
  };
};

/**
 * Trang Nhật ký (`/audit`): chưa đăng nhập thì về `/login`, thiếu quyền `identity.audit.read` thì báo.
 * Danh sách người chỉ đọc khi có `identity.staff.read`; không có thì bỏ cả bộ lọc người.
 *
 * @param props - `searchParams` là bộ lọc trên URL.
 * @returns Nhật ký hoặc thông báo thiếu quyền.
 * @throws Error khi BFF lỗi, để `error.tsx` báo.
 */
const AuditPage = async ({ searchParams }: { searchParams: Promise<Search> }) => {
  const session = await getSession();
  if (session.state !== "signed_in") redirect("/login");
  if (!can(session.user, "identity.audit.read")) return <Forbidden />;
  const canReadStaff = can(session.user, "identity.staff.read");
  const filter = filterFrom(await searchParams);
  if (!canReadStaff) filter.actorId = undefined;
  const client = await bff();
  const { page, action, actorId, from, to } = filter;
  const query = { page, action, actorId, from: from && vietnamMidnight(from), to: to && vietnamMidnight(to, 1) };
  const [audit, staff] = await Promise.all([client.GET("/api/audit", { params: { query } }), canReadStaff ? client.GET("/api/staff") : undefined]);
  if (!audit.data) throw new Error(`bff-admin trả ${audit.response.status}`);
  if (staff && !staff.data) throw new Error(`bff-admin trả ${staff.response.status}`);
  const people = staff?.data?.items.map(({ id, displayName, email }) => ({ id, displayName, email }));
  return <AuditLog page={audit.data} people={people} filter={filter} />;
};

export default AuditPage;
