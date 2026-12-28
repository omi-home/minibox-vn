import { cache } from "react";
import { bff } from "@/shared/api/bff";
import type { Session } from "@/shared/model/session";

/**
 * Phiên của request (một lần gọi BFF mỗi lần render).
 *
 * @returns Phiên; `state` là `anonymous` khi chưa đăng nhập.
 * @throws Error khi BFF lỗi, để `error.tsx` báo lỗi thay vì coi như chưa đăng nhập.
 */
export const getSession = cache(async (): Promise<Session> => {
  const { data, response } = await (await bff()).GET("/api/session");
  if (!data) throw new Error(`bff-admin trả ${response.status}`);
  return data as Session;
});
