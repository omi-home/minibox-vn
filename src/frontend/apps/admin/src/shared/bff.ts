import { type AdminClient, createAdminClient } from "@minibox/api-clients";
import { headers } from "next/headers";
import { cache } from "react";

/** Thời gian tối đa chờ BFF trả lời; quá hạn thì `getSession` lỗi và trang báo lỗi. */
const BFF_TIMEOUT_MS = 3000;

/** Phiên do bff-admin trả (`GET /api/session`): `state` và người dùng; token không bao giờ tới Next. */
export type Session = { state: "anonymous" } | { state: "signed_in"; user: { id: string; email: string; displayName: string; kind: "customer" | "staff" } };

/** Header của request trình duyệt chuyển tiếp sang BFF: phiên và origin (BFF kiểm Origin ở request ghi). */
const FORWARDED_HEADERS = ["cookie", "origin"];

/**
 * URL nội bộ của bff-admin.
 *
 * @returns `BFF_ADMIN_URL`.
 * @throws Error khi thiếu `BFF_ADMIN_URL`.
 */
export function bffUrl(): string {
  const url = process.env.BFF_ADMIN_URL;
  if (!url) throw new Error("Thiếu BFF_ADMIN_URL");
  return url;
}

/**
 * Client bff-admin cho Server Component: gọi qua mạng nội bộ, chuyển tiếp `Cookie` và `Origin` của request hiện tại, không cache.
 *
 * @returns Client có kiểu sinh từ `contracts/openapi/bff-admin.yaml`.
 */
export async function bff(): Promise<AdminClient> {
  const incoming = await headers();
  const forwarded = new Headers();
  for (const name of FORWARDED_HEADERS) {
    const value = incoming.get(name);
    if (value) forwarded.set(name, value);
  }
  return createAdminClient({
    baseUrl: bffUrl(),
    fetch: (input, init) => {
      const merged = new Headers(input instanceof Request ? input.headers : init?.headers);
      forwarded.forEach((value, name) => merged.set(name, value));
      return fetch(input, { ...init, headers: merged, cache: "no-store", signal: init?.signal ?? AbortSignal.timeout(BFF_TIMEOUT_MS) });
    },
  });
}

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
