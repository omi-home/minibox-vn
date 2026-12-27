import { afterEach, expect, test, vi } from "vitest";
import { api } from "./client";

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  vi.unstubAllGlobals();
  fetchMock.mockReset();
});

test("api() gọi cùng origin với trang admin", async () => {
  vi.stubGlobal("fetch", fetchMock);
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
  const { response } = await api().POST("/api/auth/login", {
    body: { identifier: "anh@minibox.vn", password: "mat-khau-du-dai-123" },
  });
  expect(response.status).toBe(204);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  const [request] = fetchMock.mock.calls[0]!;
  expect((request as Request).url).toBe(`${window.location.origin}/api/auth/login`);
  expect((request as Request).method).toBe("POST");
});
