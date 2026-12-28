import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { StaffForm } from "./StaffForm";

// Radix đo nút radio bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  router.replace.mockReset();
});

const roles = [
  { code: "warehouse", name: "Nhân viên kho" },
  { code: "qc", name: "QC và bảo hành" },
];
const url = "https://admin.minibox.test/activate#token=tok-anh";
const created = () => Response.json({ id: "nv-2", activationUrl: url }, { status: 201 });
const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });

const mount = (canAssign = true) =>
  render(
    <StepUpProvider>
      <StaffForm roles={roles} canAssign={canAssign} />
    </StepUpProvider>,
  );

const name = () => screen.getByRole("textbox", { name: /Họ tên/ }) as HTMLInputElement;
const email = () => screen.getByRole("textbox", { name: /Email/ }) as HTMLInputElement;
const role = () => screen.getByRole("combobox", { name: /Vai trò/ }) as HTMLSelectElement;
const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const submit = () => fireEvent.click(screen.getByRole("button", { name: "Tạo và lấy link" }));

const fill = () => {
  type(name(), "  Đức Ánh ");
  type(email(), " anh@minibox.test ");
  type(role(), "warehouse");
  fireEvent.click(screen.getByRole("radio", { name: "Chỉ farm hoặc kho được giao" }));
  type(screen.getByRole("textbox", { name: "Mã kho" }), "kho-hn, kho-hcm");
};

const body = {
  displayName: "Đức Ánh",
  email: "anh@minibox.test",
  assignments: [{ roleCode: "warehouse", farms: [], warehouses: ["kho-hn", "kho-hcm"] }],
};
const sent = async (call: number) => {
  const request = fetchMock.mock.calls[call]![0] as Request;
  return [request.method, new URL(request.url).pathname, await request.clone().json()];
};
const keyOf = (call: number) => (fetchMock.mock.calls[call]![0] as Request).headers.get("Idempotency-Key");
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

test("tiêu đề, gợi ý và đường Hủy về danh sách", () => {
  mount();
  expect(screen.getByRole("heading", { level: 1, name: "Thêm nhân viên" })).toBeTruthy();
  expect(screen.getByText("Tạo xong, hệ thống hiện link kích hoạt để bạn gửi cho người đó.")).toBeTruthy();
  expect(screen.getByText("Dùng để đăng nhập.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Hủy" }).getAttribute("href")).toBe("/staff");
  expect([name().required, email().required, email().type]).toEqual([true, true, "email"]);
});

test("gửi đúng dữ liệu qua useStepUp: xác thực lại rồi gửi lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(new Response(null, { status: 204 })).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  type(screen.getByLabelText(/Mã xác thực/), "123456");
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
  expect(fetchMock).toHaveBeenCalledTimes(3);
  expect(await sent(0)).toEqual(["POST", "/api/staff", body]);
  expect(await sent(2)).toEqual(["POST", "/api/staff", body]);
});

test("đóng hộp thoại xác thực: form giữ nguyên dữ liệu và gửi lại được", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Tạo và lấy link" }).getAttribute("aria-busy")).toBeNull());
  expect([name().value, email().value, role().value]).toEqual(["  Đức Ánh ", "anh@minibox.test", "warehouse"]);
  expect((screen.getByRole("textbox", { name: "Mã kho" }) as HTMLInputElement).value).toBe("kho-hn, kho-hcm");
  expect(screen.queryByRole("alert")).toBeNull();
  submit();
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
});

test.each([
  ["email_taken", 409, email, "Email này đã được sử dụng. Hãy dùng email khác."],
  ["email_invalid", 400, email, "Địa chỉ email chưa hợp lệ. Hãy kiểm tra lại email."],
  ["display_name_invalid", 400, name, "Tên hiển thị không hợp lệ. Hãy nhập tên từ 1 đến 100 ký tự."],
])("%s: lỗi dưới đúng ô, không mở link", async (code, status, field, text) => {
  fetchMock.mockResolvedValueOnce(problem(status, code));
  mount();
  fill();
  submit();
  expect(await screen.findByText(text)).toBeTruthy();
  expect(field().getAttribute("aria-invalid")).toBe("true");
  expect(document.getElementById(field().getAttribute("aria-describedby")!.split(" ").at(-1)!)?.textContent).toBe(text);
  expect([name(), email()].filter((el) => el.getAttribute("aria-invalid"))).toHaveLength(1);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(router.replace).not.toHaveBeenCalled();
});

test.each([
  ["lỗi khác", () => Promise.resolve(problem(403, "privilege_exceeded")), "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện."],
  ["mất mạng", () => Promise.reject(new TypeError("offline")), "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút."],
])("%s: báo trên form, giữ dữ liệu, gửi lại được và xóa lỗi cũ", async (_, answer, text) => {
  fetchMock.mockImplementationOnce(answer).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  expect((await screen.findByRole("alert")).textContent).toBe(text);
  expect([name(), email()].filter((el) => el.getAttribute("aria-invalid"))).toEqual([]);
  expect(name().value).toBe("  Đức Ánh ");
  submit();
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
  expect(screen.queryByText(text)).toBeNull();
});

test("mất mạng rồi bấm lại không sửa gì thì cùng khóa; sửa một ô thì khóa khác", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("offline")).mockRejectedValueOnce(new TypeError("offline")).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  expect(keyOf(0)).toMatch(UUID);
  expect(await screen.findByRole("alert")).toBeTruthy();
  submit();
  expect(keyOf(1)).toBe(keyOf(0));
  expect(await screen.findByRole("alert")).toBeTruthy();
  type(email(), "duc@minibox.test");
  submit();
  expect(keyOf(2)).toMatch(UUID);
  expect(keyOf(2)).not.toBe(keyOf(0));
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
});

test("401 step_up_required xác thực xong thì lần gửi thứ hai cùng khóa", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(new Response(null, { status: 204 })).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  type(screen.getByLabelText(/Mã xác thực/), "123456");
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
  expect(keyOf(0)).toMatch(UUID);
  expect(keyOf(2)).toBe(keyOf(0));
});

test("409 idempotency_result_withheld: hiện đúng câu Task 6 cuối form, không mở hộp thoại link, gửi lại dùng khóa mới", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "idempotency_result_withheld")).mockResolvedValueOnce(created());
  mount();
  fill();
  submit();
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe("Thao tác đã được thực hiện. Nếu chưa nhận được link kích hoạt, hãy mở nhân viên này và bấm Cấp lại link.");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(router.replace).not.toHaveBeenCalled();
  submit();
  expect(await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" })).toBeTruthy();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
});

test("bấm hai lần khi đang gửi chỉ gửi một lần", async () => {
  fetchMock.mockReturnValue(new Promise(() => {}));
  const { container } = mount();
  fill();
  fireEvent.submit(container.querySelector("form")!);
  fireEvent.submit(container.querySelector("form")!);
  await waitFor(() => expect(screen.getByRole("button", { name: "Tạo và lấy link" }).getAttribute("aria-busy")).toBe("true"));
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

test("phân công chưa hợp lệ: hiện lỗi và không gửi", () => {
  mount();
  type(name(), "Đức Ánh");
  type(email(), "anh@minibox.test");
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.submit(screen.getByRole("button", { name: "Tạo và lấy link" }).closest("form")!);
  expect(screen.getByRole("alert").textContent).toBe("Hãy chọn một vai trò.");
  expect(fetchMock).not.toHaveBeenCalled();
});

test("gỡ hết phân công: báo chưa giao vai trò và gửi danh sách rỗng", async () => {
  fetchMock.mockResolvedValueOnce(created());
  mount();
  expect(screen.queryByText(/Chưa giao vai trò/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Gỡ phân công 1" }));
  expect(screen.getByText("Chưa giao vai trò. Người này đăng nhập được nhưng chưa thấy mục nào.")).toBeTruthy();
  type(name(), "Đức Ánh");
  type(email(), "anh@minibox.test");
  submit();
  await screen.findByRole("dialog");
  expect(await sent(0)).toEqual(["POST", "/api/staff", { ...body, assignments: [] }]);
});

test("không được giao vai trò: ẩn phần vai trò và không gửi assignments", async () => {
  fetchMock.mockResolvedValueOnce(created());
  mount(false);
  expect(screen.queryByText("Vai trò và phạm vi")).toBeNull();
  expect(screen.queryByRole("combobox")).toBeNull();
  type(name(), "Đức Ánh");
  type(email(), "anh@minibox.test");
  submit();
  await screen.findByRole("dialog");
  expect(await sent(0)).toEqual(["POST", "/api/staff", { displayName: "Đức Ánh", email: "anh@minibox.test" }]);
});

test("thành công: hiện link một lần, link không vào URL hay storage, đóng thì sang chi tiết", async () => {
  fetchMock.mockResolvedValueOnce(created());
  const before = window.location.href;
  mount();
  fill();
  submit();
  const dialog = await screen.findByRole("dialog", { name: "Đã tạo tài khoản Đức Ánh" });
  expect(within(dialog).getByText(url)).toBeTruthy();
  expect(within(dialog).getByText("Link chỉ hiện một lần")).toBeTruthy();
  expect(router.replace).not.toHaveBeenCalled();
  expect(window.location.href).toBe(before);
  expect(JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.cookie])).not.toContain("tok-anh");
  fireEvent.click(within(dialog).getAllByRole("button", { name: "Đóng" })[0]!);
  expect(router.replace.mock.calls).toEqual([["/staff/nv-2"]]);
  expect(screen.queryByText(url)).toBeNull();
});
