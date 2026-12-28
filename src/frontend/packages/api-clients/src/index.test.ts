import { describe, expect, it, vi } from "vitest";
import { createAdminClient, problemCode } from "./index.js";

describe("createAdminClient", () => {
  it("gửi đúng method, URL và body cho đăng nhập", async () => {
    const fetchFn = vi.fn(async () => new Response(null, { status: 204 }));
    const client = createAdminClient({
      baseUrl: "https://admin.example",
      fetch: fetchFn as typeof fetch,
    });

    const result = await client.POST("/api/auth/login", {
      body: { identifier: "chu@minibox.vn", password: "secret-password" },
    });

    expect(result.error).toBeUndefined();
    expect(fetchFn).toHaveBeenCalledTimes(1);
    const request = (fetchFn.mock.calls[0] as unknown as [Request])[0];
    expect(request).toBeInstanceOf(Request);
    expect(request.url).toBe("https://admin.example/api/auth/login");
    expect(request.method).toBe("POST");
    expect(await request.json()).toEqual({
      identifier: "chu@minibox.vn",
      password: "secret-password",
    });
  });

  it("trả error khi đăng nhập sai, problemCode đọc được mã lỗi", async () => {
    const fetchFn = vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            type: "urn:minibox:error:invalid_credentials",
            title: "Sai thông tin đăng nhập",
            status: 401,
            code: "invalid_credentials",
          }),
          {
            status: 401,
            headers: { "content-type": "application/problem+json" },
          },
        ),
    );
    const client = createAdminClient({
      baseUrl: "https://admin.example",
      fetch: fetchFn as typeof fetch,
    });

    const { error } = await client.POST("/api/auth/login", {
      body: { identifier: "chu@minibox.vn", password: "sai" },
    });

    expect(problemCode(error)).toBe("invalid_credentials");
  });
});

describe("problemCode", () => {
  it("đọc code từ problem object", () => {
    expect(
      problemCode({
        type: "urn:minibox:error:invalid_credentials",
        title: "Sai thông tin đăng nhập",
        status: 401,
        code: "invalid_credentials",
      }),
    ).toBe("invalid_credentials");
  });

  it("trả undefined với giá trị lạ", () => {
    expect(problemCode(undefined)).toBeUndefined();
    expect(problemCode(null)).toBeUndefined();
    expect(problemCode("lỗi mạng")).toBeUndefined();
    expect(problemCode(42)).toBeUndefined();
    expect(problemCode({ code: 401 })).toBeUndefined();
    expect(problemCode({ title: "không có code" })).toBeUndefined();
  });
});
