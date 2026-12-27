import { type AdminClient, createAdminClient } from "@minibox/api-clients";

/**
 * Client gọi API từ trình duyệt, cùng origin với trang admin.
 *
 * @returns Client `openapi-fetch` đã gắn kiểu cho mọi đường dẫn của `bff-admin`.
 */
export function api(): AdminClient {
  return createAdminClient({ baseUrl: window.location.origin });
}
