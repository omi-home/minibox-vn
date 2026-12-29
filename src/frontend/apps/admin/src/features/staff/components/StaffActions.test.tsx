import { toast } from "@minibox/ui";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { StepUpProvider } from "@/features/auth/components/StepUpProvider";
import { StaffActions } from "./StaffActions";

// Radix đo nút radio bằng ResizeObserver, jsdom không có.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const router = { refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
// Hàng đợi toast là biến toàn cục của module: mock để mỗi ca chỉ thấy toast của chính nó.
vi.mock("@minibox/ui", async (importOriginal) => ({ ...(await importOriginal<typeof import("@minibox/ui")>()), toast: vi.fn() }));

const fetchMock = vi.fn<typeof fetch>();
beforeEach(() => vi.stubGlobal("fetch", fetchMock));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  fetchMock.mockReset();
  vi.mocked(toast).mockReset();
  router.refresh.mockReset();
});

const url = "https://admin.minibox.test/activate#token=tok-anh";
const ok = () => new Response(null, { status: 204 });
const issued = () => Response.json({ activationUrl: url });
const problem = (status: number, code: string) => Response.json({ code }, { status, headers: { "content-type": "application/problem+json" } });
const request = async (call: number) => {
  const req = fetchMock.mock.calls[call]![0] as Request;
  return [req.method, new URL(req.url).pathname];
};

const mount = (status: "pending" | "active" | "locked", lastActiveOwner = false) =>
  render(
    <StepUpProvider>
      <StaffActions staff={{ id: "nv-7", displayName: "Đức Ánh", status, lastActiveOwner }} />
    </StepUpProvider>,
  );

const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const confirm = (label: string) => fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: label }));
const keyOf = (call: number) => (fetchMock.mock.calls[call]![0] as Request).headers.get("Idempotency-Key");
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

test("khóa: hỏi xác nhận, gửi lệnh, toast và tải lại dữ liệu", async () => {
  fetchMock.mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  const dialog = await screen.findByRole("alertdialog", { name: "Khóa tài khoản Đức Ánh?" });
  expect(within(dialog).getByText("Người này bị đăng xuất khỏi mọi thiết bị trong 5 phút và không đăng nhập lại được cho tới khi bạn mở khóa.")).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/lock"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test("chủ shop hoạt động cuối cùng: không có nút, có câu giải thích", () => {
  mount("active", true);
  expect(screen.queryByRole("button", { name: "Khóa tài khoản" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Cấp lại link kích hoạt" })).toBeNull();
  expect(screen.getByText("Đây là chủ shop duy nhất đang hoạt động nên không khóa hoặc gỡ vai trò được. Giao vai trò Chủ shop cho người khác trước.")).toBeTruthy();
});

test("tài khoản đã khóa: chỉ có nút mở khóa, mở xong thì toast và tải lại", async () => {
  fetchMock.mockResolvedValueOnce(ok());
  mount("locked");
  expect(screen.queryByRole("button", { name: "Khóa tài khoản" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Cấp lại link kích hoạt" })).toBeNull();
  click("Mở khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã mở khóa Đức Ánh" }));
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test.each([
  ["pending", "Link cũ sẽ hết hiệu lực ngay."],
  ["active", "Người này bị đăng xuất khỏi mọi thiết bị, phải đặt lại mật khẩu và xác thực hai lớp."],
] as const)("cấp lại link (%s): hỏi xác nhận rồi mở hộp thoại link, không phải link mới tạo", async (status, description) => {
  fetchMock.mockResolvedValueOnce(issued());
  mount(status);
  click("Cấp lại link kích hoạt");
  expect(await screen.findByText(description)).toBeTruthy();
  confirm("Cấp link mới");
  expect(await screen.findByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeTruthy();
  expect(screen.getByText(url)).toBeTruthy();
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/activation-link"]);
  expect(router.refresh).toHaveBeenCalledTimes(1);
});

test("privilege_exceeded: toast lỗi, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(403, "privilege_exceeded"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Thao tác này vượt quá quyền của bạn. Hãy nhờ người có quyền cao hơn thực hiện." }));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(router.refresh).not.toHaveBeenCalled();
});

test("mất mạng: toast chung, không tải lại", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(router.refresh).not.toHaveBeenCalled();
});

test("step_up_required: xác thực lại rồi gửi lại đúng một lần", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect([await request(0), await request(1), await request(2)]).toEqual([
    ["POST", "/api/staff/nv-7/lock"],
    ["POST", "/api/auth/mfa/verify"],
    ["POST", "/api/staff/nv-7/lock"],
  ]);
});

test("đóng hộp thoại xác thực: không gửi lại, không toast, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required"));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Xác thực lại" })).toBeNull());
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(toast).not.toHaveBeenCalled();
  expect(router.refresh).not.toHaveBeenCalled();
});

test("mở khóa đang chờ: bấm lần hai trước khi giao diện cập nhật không gửi thêm lệnh", async () => {
  // Lần gửi đầu được giữ ở trạng thái chờ bằng promise tự điều khiển; không dùng hẹn giờ.
  let finish!: (response: Response) => void;
  fetchMock.mockReturnValueOnce(new Promise<Response>((resolve) => (finish = resolve)));
  mount("locked");
  const unlock = screen.getByRole("button", { name: "Mở khóa tài khoản" });
  act(() => {
    fireEvent.click(unlock);
    fireEvent.click(unlock);
  });
  await waitFor(() => expect(unlock.getAttribute("aria-busy")).toBe("true"));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  finish(ok());
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã mở khóa Đức Ánh" }));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(await request(0)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
});

test.each([
  ["thành công", () => Promise.resolve(ok())],
  ["API trả lỗi", () => Promise.resolve(problem(409, "conflict"))],
  ["mất mạng", () => Promise.reject(new TypeError("fetch failed"))],
] as const)("mở khóa (%s): nhả trạng thái đang chờ, bấm lại gửi được", async (_, first) => {
  fetchMock.mockImplementationOnce(first).mockResolvedValueOnce(ok());
  mount("locked");
  click("Mở khóa tài khoản");
  await waitFor(() => expect(screen.getByRole("button", { name: "Mở khóa tài khoản" }).getAttribute("aria-busy")).toBeNull());
  click("Mở khóa tài khoản");
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(await request(1)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
});

test("mở khóa bị dừng vì đóng hộp thoại xác thực: nhả trạng thái, bấm lại gửi được", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(ok());
  mount("locked");
  click("Mở khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Mở khóa tài khoản" }).getAttribute("aria-busy")).toBeNull());
  click("Mở khóa tài khoản");
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(await request(1)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
});

test("khóa mất mạng bấm lại giữ cùng khóa", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(keyOf(0)).toMatch(UUID);
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(keyOf(1)).toBe(keyOf(0));
  expect(await request(1)).toEqual(["POST", "/api/staff/nv-7/lock"]);
});

test("khóa xong mở khóa dùng khóa khác; đóng xác thực rồi bấm lại giữ khóa mở khóa", async () => {
  fetchMock
    .mockResolvedValueOnce(ok())
    .mockResolvedValueOnce(problem(401, "step_up_required"))
    .mockResolvedValueOnce(ok());
  const { rerender } = mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(keyOf(0)).toMatch(UUID);
  rerender(
    <StepUpProvider>
      <StaffActions staff={{ id: "nv-7", displayName: "Đức Ánh", status: "locked", lastActiveOwner: false }} />
    </StepUpProvider>,
  );
  click("Mở khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
  fireEvent.click(screen.getByRole("button", { name: "Đóng" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Xác thực lại" })).toBeNull());
  click("Mở khóa tài khoản");
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3));
  expect(keyOf(2)).toBe(keyOf(1));
  expect(await request(2)).toEqual(["POST", "/api/staff/nv-7/unlock"]);
});

test("401 step_up_required khi khóa: xác thực xong gửi lại cùng khóa", async () => {
  fetchMock.mockResolvedValueOnce(problem(401, "step_up_required")).mockResolvedValueOnce(new Response(null, { status: 204 })).mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await screen.findByRole("dialog", { name: "Xác thực lại" });
  fireEvent.change(screen.getByLabelText(/Mã xác thực/), { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Xác thực và tiếp tục" }));
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(keyOf(0)).toMatch(UUID);
  expect(keyOf(2)).toBe(keyOf(0));
});

test("cấp lại link nhận 409 idempotency_result_withheld: toast đúng câu, không mở hộp link, bấm lại gửi khóa mới và hiện link", async () => {
  fetchMock.mockResolvedValueOnce(problem(409, "idempotency_result_withheld")).mockResolvedValueOnce(issued());
  mount("pending");
  click("Cấp lại link kích hoạt");
  confirm("Cấp link mới");
  await waitFor(() =>
    expect(toast).toHaveBeenCalledWith({
      tone: "danger",
      title: "Thao tác đã được thực hiện. Nếu chưa nhận được link kích hoạt, hãy mở nhân viên này và bấm Cấp lại link.",
    }),
  );
  expect(screen.queryByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeNull();
  expect(keyOf(0)).toMatch(UUID);
  click("Cấp lại link kích hoạt");
  confirm("Cấp link mới");
  expect(await screen.findByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeTruthy();
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
  expect(await request(1)).toEqual(["POST", "/api/staff/nv-7/activation-link"]);
});

test("cấp lại link mất mạng bấm lại giữ cùng khóa", async () => {
  fetchMock.mockRejectedValueOnce(new TypeError("fetch failed")).mockResolvedValueOnce(issued());
  mount("pending");
  click("Cấp lại link kích hoạt");
  confirm("Cấp link mới");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(keyOf(0)).toMatch(UUID);
  click("Cấp lại link kích hoạt");
  confirm("Cấp link mới");
  expect(await screen.findByRole("dialog", { name: "Link mới cho Đức Ánh" })).toBeTruthy();
  expect(keyOf(1)).toBe(keyOf(0));
});

test("khóa thành công rồi bấm khóa lại cùng nội dung dùng khóa mới", async () => {
  fetchMock.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ title: "Đã khóa Đức Ánh" }));
  expect(keyOf(0)).toMatch(UUID);
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  expect(keyOf(1)).toMatch(UUID);
  expect(keyOf(1)).not.toBe(keyOf(0));
});

test("502 thân rỗng: toast lỗi, không báo đã khóa, không tải lại", async () => {
  fetchMock.mockResolvedValueOnce(new Response(null, { status: 502, headers: { "Content-Length": "0" } }));
  mount("active");
  click("Khóa tài khoản");
  confirm("Khóa tài khoản");
  await waitFor(() => expect(toast).toHaveBeenCalledWith({ tone: "danger", title: "Hệ thống tạm thời gián đoạn. Thử lại sau ít phút." }));
  expect(toast).toHaveBeenCalledTimes(1);
  expect(router.refresh).not.toHaveBeenCalled();
});
